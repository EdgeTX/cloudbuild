package database

import (
	"fmt"
	"strings"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// sqlitePrefix is how the address of a SQLite database starts.
const sqlitePrefix = "file:"

// IsSQLite tells whether the address is the one of a SQLite file. All others
// belong to Postgres.
func IsSQLite(dsn string) bool {
	return strings.HasPrefix(dsn, sqlitePrefix)
}

func New(dsn string) (*gorm.DB, error) {
	if IsSQLite(dsn) {
		return openSQLite(strings.TrimPrefix(dsn, sqlitePrefix))
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to the database: %w", err)
	}
	return db, nil
}

// Close closes all connections. It is only needed for databases that are not
// used until the end of the program.
func Close(db *gorm.DB) error {
	pool, err := db.DB()
	if err != nil {
		return err
	}
	return pool.Close()
}
