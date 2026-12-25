package database_test

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/edgetx/cloudbuild/auth"
	"github.com/edgetx/cloudbuild/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	otherProcessEnv = "EBUILD_TEST_LOCKED_FILE"

	// Where SQLite locks the database file while it is in use.
	sharedLockStart = 0x40000000 + 2
	sharedLockSize  = 510
)

// TestOtherProcess is not a test, but the program run by inUseByThisProcess.
func TestOtherProcess(t *testing.T) {
	path := os.Getenv(otherProcessEnv)
	if path == "" {
		t.Skip("only used by other tests")
	}
	file, err := os.Open(path) //nolint:gosec // given by inUseByThisProcess
	require.NoError(t, err)
	defer file.Close()
	lock := syscall.Flock_t{
		Type: syscall.F_WRLCK, Whence: io.SeekStart, Start: sharedLockStart, Len: sharedLockSize,
	}
	require.NoError(t, syscall.FcntlFlock(file.Fd(), syscall.F_GETLK, &lock))
	fmt.Printf("in use: %t\n", lock.Type != syscall.F_UNLCK)
}

// inUseByThisProcess tells what other processes see: only they can check it.
func inUseByThisProcess(t *testing.T, dsn string) bool {
	t.Helper()
	cmd := exec.CommandContext( //nolint:gosec // this program
		context.Background(), os.Args[0], "-test.run=^TestOtherProcess$")
	cmd.Env = append(os.Environ(), otherProcessEnv+"="+strings.TrimPrefix(dsn, "file:"))
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	require.Contains(t, string(output), "in use: ")
	return strings.Contains(string(output), "in use: true")
}

// If other processes, such as a Python script, believe that the database is not
// in use, they delete the log with the latest changes when they are done. All
// changes made after that are lost.
func TestOtherProcessesSeeThatDatabaseIsInUse(t *testing.T) {
	// what else the API does while it uses the database
	for name, action := range map[string]func(t *testing.T, dsn string){
		"nothing": func(*testing.T, string) {},
		"open again": func(t *testing.T, dsn string) {
			t.Helper()
			open(t, dsn)
		},
		"migrate": func(t *testing.T, dsn string) {
			t.Helper()
			require.NoError(t, database.Migrate(dsn))
		},
		"backup": func(t *testing.T, dsn string) {
			t.Helper()
			require.NoError(t, database.Backup(
				context.Background(), dsn, filepath.Join(t.TempDir(), "backup.db")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			dsn := newDSN(t, "test.db")
			db := migrated(t, dsn)
			require.NoError(t, db.Create(&auth.AuthToken{AccessKey: "1"}).Error)
			action(t, dsn)
			assert.True(t, inUseByThisProcess(t, dsn))
			require.NoError(t, database.Close(db))
		})
	}

	t.Run("closed", func(t *testing.T) {
		dsn := newDSN(t, "test.db")
		require.NoError(t, database.Migrate(dsn))
		assert.False(t, inUseByThisProcess(t, dsn))
	})
}
