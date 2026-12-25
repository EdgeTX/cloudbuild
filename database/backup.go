package database

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const backupInterval = 24 * time.Hour

// Backup writes a copy of a SQLite database that is in use to a file. The file
// is only replaced once the new copy is complete and checked.
func Backup(ctx context.Context, dsn, path string) error {
	if !IsSQLite(dsn) {
		return ErrNotSQLite
	}
	// Don't create an empty database, and then a backup of it.
	source, _, _ := strings.Cut(strings.TrimPrefix(dsn, sqlitePrefix), "?")
	if _, err := os.Stat(source); err != nil {
		return err
	}
	db, err := New(dsn)
	if err != nil {
		return err
	}
	defer Close(db) //nolint:errcheck // only read from

	tmp := path + ".new"
	if err := removeSQLite(tmp); err != nil {
		return err
	}
	defer removeSQLite(tmp) //nolint:errcheck // already moved, or incomplete
	// SQLite accepts an empty file, which keeps the permissions.
	file, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := db.WithContext(ctx).Exec("VACUUM INTO ?", tmp).Error; err != nil {
		return fmt.Errorf("failed to copy the database: %w", err)
	}
	if err := check(ctx, tmp); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func removeSQLite(path string) error {
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func check(ctx context.Context, path string) error {
	db, err := openSQLite(path)
	if err != nil {
		return err
	}
	defer Close(db) //nolint:errcheck // only read from
	return checkIntegrity(db.WithContext(ctx))
}

func checkIntegrity(db *gorm.DB) error {
	var problems []string
	if err := db.Raw("PRAGMA integrity_check").Scan(&problems).Error; err != nil {
		return err
	}
	if len(problems) != 1 || problems[0] != "ok" {
		return fmt.Errorf("%w: %s", ErrDamaged, strings.Join(problems, "; "))
	}
	return nil
}

// RunBackups makes a backup now and then once a day.
func RunBackups(ctx context.Context, dsn, path string) {
	for {
		start := time.Now()
		if err := Backup(ctx, dsn, path); err != nil {
			log.Errorf("database backup failed: %s", err)
		} else {
			log.Infof("database backup finished after %s", time.Since(start).Round(time.Millisecond))
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backupInterval):
		}
	}
}
