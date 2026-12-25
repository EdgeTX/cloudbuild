package database

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/schema"
)

const copyBatchSize = 100

var (
	ErrTargetNotEmpty = errors.New("target database is not empty")
	ErrCopyDiffers    = errors.New("copy differs from the source")
)

// TableCopy is the result of Copy for one table.
type TableCopy struct {
	Table string
	Rows  int
}

type checksum [sha256.Size]byte

// Copy copies all tables into another, empty database, and then compares each
// row. The target is left empty if anything goes wrong.
func Copy(from, to string) ([]TableCopy, error) {
	src, err := New(from)
	if err != nil {
		return nil, err
	}
	defer Close(src) //nolint:errcheck // only read from
	if err := Migrate(to); err != nil {
		return nil, fmt.Errorf("failed to prepare the target: %w", err)
	}
	dst, err := New(to)
	if err != nil {
		return nil, err
	}

	var tables []TableCopy
	err = snapshot(src, func(src *gorm.DB) error {
		return dst.Transaction(func(dst *gorm.DB) error {
			for _, model := range models {
				table, err := copyTable(src, dst, model)
				if err != nil {
					return fmt.Errorf("%T: %w", model, err)
				}
				tables = append(tables, *table)
			}
			return nil
		})
	})
	if err == nil && IsSQLite(to) {
		err = checkIntegrity(dst)
	}
	if err = errors.Join(err, Close(dst)); err != nil {
		return nil, err
	}
	return tables, nil
}

// snapshot makes all tables be read as of the same moment.
func snapshot(db *gorm.DB, fn func(*gorm.DB) error) error {
	if db.Name() != "postgres" {
		return db.Transaction(fn)
	}
	return db.Transaction(fn, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

func copyTable(src, dst *gorm.DB, model any) (*TableCopy, error) {
	stmt := &gorm.Statement{DB: src}
	if err := stmt.Parse(model); err != nil {
		return nil, err
	}
	var count int64
	if err := dst.Model(model).Count(&count).Error; err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, fmt.Errorf("%w: %d rows in %s", ErrTargetNotEmpty, count, stmt.Table)
	}
	written, err := copyRows(src, dst, stmt.Schema, model)
	if err != nil {
		return nil, err
	}
	rows := len(written)
	if err := compareRows(dst, stmt.Schema, model, written); err != nil {
		return nil, err
	}
	return &TableCopy{Table: stmt.Table, Rows: rows}, nil
}

// copyRows returns the checksums of the copied rows by primary key.
func copyRows(src, dst *gorm.DB, sch *schema.Schema, model any) (map[string]checksum, error) {
	written := map[string]checksum{}
	batch := reflect.New(reflect.SliceOf(sch.ModelType))
	flush := func() error {
		if batch.Elem().Len() == 0 {
			return nil
		}
		// Hooks would replace the IDs.
		err := dst.Session(&gorm.Session{SkipHooks: true}).
			Omit(clause.Associations).Create(batch.Interface()).Error
		batch.Elem().SetLen(0)
		return err
	}
	err := eachRow(src, sch, model, func(row reflect.Value) error {
		key, sum, err := rowChecksum(sch, row)
		if err != nil {
			return err
		}
		written[key] = sum
		batch.Elem().Set(reflect.Append(batch.Elem(), row))
		if batch.Elem().Len() < copyBatchSize {
			return nil
		}
		return flush()
	})
	if err != nil {
		return nil, err
	}
	return written, flush()
}

func compareRows(db *gorm.DB, sch *schema.Schema, model any, want map[string]checksum) error {
	err := eachRow(db, sch, model, func(row reflect.Value) error {
		key, sum, err := rowChecksum(sch, row)
		if err != nil {
			return err
		}
		if wantSum, ok := want[key]; !ok || wantSum != sum {
			return fmt.Errorf("%w: row %s in %s", ErrCopyDiffers, key, sch.Table)
		}
		delete(want, key)
		return nil
	})
	if err != nil {
		return err
	}
	if len(want) > 0 {
		return fmt.Errorf("%w: %d rows missing in %s", ErrCopyDiffers, len(want), sch.Table)
	}
	return nil
}

func eachRow(db *gorm.DB, sch *schema.Schema, model any, fn func(reflect.Value) error) error {
	rows, err := db.Model(model).Order(sch.PrioritizedPrimaryField.DBName).Rows()
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		row := reflect.New(sch.ModelType)
		if err := db.ScanRows(rows, row.Interface()); err != nil {
			return err
		}
		if err := fn(row.Elem()); err != nil {
			return err
		}
	}
	return rows.Err()
}

// rowChecksum returns the primary key and a checksum of all columns. Times are
// compared as moments, and JSON by its content.
func rowChecksum(sch *schema.Schema, row reflect.Value) (string, checksum, error) {
	columns := make(map[string]any, len(sch.DBNames))
	for _, name := range sch.DBNames {
		value := reflect.Indirect(row.FieldByIndex(sch.FieldsByDBName[name].StructField.Index))
		if !value.IsValid() {
			columns[name] = nil
			continue
		}
		switch v := value.Interface().(type) {
		case time.Time:
			columns[name] = v.UTC().Format(time.RFC3339Nano)
		case json.Marshaler:
			data, err := v.MarshalJSON()
			if err != nil {
				return "", checksum{}, err
			}
			var content any
			if err := json.Unmarshal(data, &content); err != nil {
				return "", checksum{}, err
			}
			columns[name] = content
		default:
			columns[name] = v
		}
	}
	data, err := json.Marshal(columns)
	if err != nil {
		return "", checksum{}, err
	}
	return fmt.Sprint(columns[sch.PrioritizedPrimaryField.DBName]), sha256.Sum256(data), nil
}
