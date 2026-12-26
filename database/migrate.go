package database

import (
	"errors"
	"fmt"
)

var models []interface{}

func RegisterModels(objs ...interface{}) {
	models = append(models, objs...)
}

func Migrate(dsn string) error {
	db, err := New(dsn)
	if err != nil {
		return err
	}
	return errors.Join(db.AutoMigrate(models...), Close(db))
}

func DropSchema(dsn string) error {
	db, err := New(dsn)
	if err != nil {
		return err
	}
	defer Close(db) //nolint:errcheck // nothing left to write

	if err := db.Migrator().DropTable(models...); err != nil {
		return fmt.Errorf("failed to drop tables: %w", err)
	}
	return nil
}
