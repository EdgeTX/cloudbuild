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

	if IsSQLite(dsn) {
		if err := db.Migrator().DropTable(models...); err != nil {
			return fmt.Errorf("failed to drop tables: %w", err)
		}
		return nil
	}
	err = db.Exec("DROP SCHEMA IF EXISTS public CASCADE;").Error
	if err != nil {
		return fmt.Errorf("failed to drop schema: %w", err)
	}
	err = db.Exec("CREATE SCHEMA IF NOT EXISTS public;").Error
	if err != nil {
		return fmt.Errorf("failed to create db: %w", err)
	}
	return nil
}
