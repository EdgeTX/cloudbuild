package database

import (
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// filePrefix is how the address of a database starts.
const filePrefix = "file:"

// filePath returns the name of the database file.
func filePath(dsn string) (string, error) {
	path, ok := strings.CutPrefix(dsn, filePrefix)
	if !ok { // may contain a password, so it isn't shown
		return "", fmt.Errorf("%w: the address has to be file:[path]", ErrNotSQLite)
	}
	path, _, _ = strings.Cut(path, "?")
	if path == "" {
		return "", ErrNoSQLiteFile
	}
	return path, nil
}

// New opens the SQLite database file:[path], and creates it if necessary.
func New(dsn string) (*gorm.DB, error) {
	path, err := filePath(dsn)
	if err != nil {
		return nil, err
	}
	return openSQLite(path)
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
