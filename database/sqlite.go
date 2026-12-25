package database

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-sqlite3"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

// sqliteDriver is SQLite with all times converted to UTC. They are stored as
// text, and can only be compared and sorted in one time zone.
const sqliteDriver = "sqlite3-utc"

var (
	ErrNoSQLiteFile = errors.New("missing name of the SQLite file")
	ErrNotSQLite    = errors.New("not a SQLite database")
	ErrDamaged      = errors.New("database is damaged")
)

func openSQLite(path string) (*gorm.DB, error) {
	path, _, _ = strings.Cut(path, "?")
	if path == "" {
		return nil, ErrNoSQLiteFile
	}
	if err := createPrivate(path); err != nil {
		return nil, fmt.Errorf("failed to create the database: %w", err)
	}

	options := url.Values{
		"_busy_timeout": {"10000"},
		"_journal_mode": {"WAL"}, // readers don't wait for writers
		"_synchronous":  {"FULL"},
		"_foreign_keys": {"1"},
		// Transactions wait for each other when they start, not when they write.
		"_txlock": {"immediate"},
	}
	dsn := sqlitePrefix + (&url.URL{Path: path}).EscapedPath() + "?" + options.Encode()
	db, err := gorm.Open(sqlite.New(sqlite.Config{DriverName: sqliteDriver, DSN: dsn}), &gorm.Config{})
	if err != nil {
		return nil, fmt.Errorf("failed to open the database: %w", err)
	}
	return db, nil
}

// createPrivate creates an empty file that only the owner can read, because the
// database contains the hashes of the tokens. SQLite gives its other files the
// same permissions.
//
// It must not open an existing database: closing it again would drop all locks
// this process has on the file, and other processes could then delete changes.
func createPrivate(path string) error {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

type utcDriver struct{ sqlite3.SQLiteDriver }

type utcConn struct{ *sqlite3.SQLiteConn }

func (d *utcDriver) Open(dsn string) (driver.Conn, error) {
	conn, err := d.SQLiteDriver.Open(dsn)
	if err != nil {
		return nil, err
	}
	sqliteConn, ok := conn.(*sqlite3.SQLiteConn)
	if !ok {
		return nil, ErrNotSQLite
	}
	return utcConn{sqliteConn}, nil
}

// CheckNamedValue is called for each value before it gets to SQLite.
func (utcConn) CheckNamedValue(arg *driver.NamedValue) error {
	value, err := driver.DefaultParameterConverter.ConvertValue(arg.Value)
	if err != nil {
		return err
	}
	if t, ok := value.(time.Time); ok {
		value = t.UTC()
	}
	arg.Value = value
	return nil
}

func init() {
	sql.Register(sqliteDriver, &utcDriver{})
}
