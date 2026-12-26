package usage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/edgetx/cloudbuild/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const day = 24 * time.Hour

func openDB(t *testing.T) (*gorm.DB, string) {
	t.Helper()
	dsn := "file:" + filepath.Join(t.TempDir(), "test.db")
	if postgres := os.Getenv("EBUILD_TEST_POSTGRES_DSN"); postgres != "" {
		dsn = postgres
		require.NoError(t, database.DropSchema(dsn))
	}
	require.NoError(t, database.Migrate(dsn))
	return connect(t, dsn), dsn
}

func connect(t *testing.T, dsn string) *gorm.DB {
	t.Helper()
	db, err := database.New(dsn)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, database.Close(db)) })
	return db
}

func newSources(t *testing.T, db *gorm.DB, now *time.Time) *Sources {
	t.Helper()
	sources, err := NewSources(db)
	require.NoError(t, err)
	sources.now = func() time.Time { return *now }
	return sources
}

func count(t *testing.T, sources *Sources, window string) int {
	t.Helper()
	require.NoError(t, sources.Save())
	n, err := sources.Count(Windows[window])
	require.NoError(t, err)
	return int(n) //nolint:gosec // small
}

func TestSameSourceCountsOnce(t *testing.T) {
	now := time.Now()
	db, _ := openDB(t)
	sources := newSources(t, db, &now)
	assert.Equal(t, 0, count(t, sources, "24h"))
	for _, address := range []string{
		"192.0.2.1", "192.0.2.1", "::ffff:192.0.2.1", // one
		"192.0.2.2",
		"2001:db8:0:1::1", "2001:db8:0:1:abcd::2", // one connection
		"2001:db8:0:2::1",
		"", "unknown", "192.0.2", // ignored
	} {
		sources.Add(address)
	}
	assert.Equal(t, 4, count(t, sources, "24h"))
	sources.Add("192.0.2.2")
	assert.Equal(t, 4, count(t, sources, "24h"))
}

func TestWindows(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 30, 0, 0, time.UTC)
	db, _ := openDB(t)
	sources := newSources(t, db, &now)
	for _, visit := range []struct {
		age     time.Duration
		address string
	}{
		{29 * day, "192.0.2.1"},
		{29 * day, "192.0.2.2"},
		{6 * day, "192.0.2.2"},
		{6 * day, "192.0.2.3"},
		{23 * time.Hour, "192.0.2.3"},
		{0, "192.0.2.4"},
	} {
		start := now
		now = now.Add(-visit.age)
		sources.Add(visit.address)
		now = start
	}
	assert.Equal(t, 2, count(t, sources, "24h"))
	assert.Equal(t, 3, count(t, sources, "7d"))
	assert.Equal(t, 4, count(t, sources, "30d"))

	now = now.Add(2 * day)
	assert.Equal(t, 0, count(t, sources, "24h"))
	assert.Equal(t, 3, count(t, sources, "30d"))
	now = now.Add(60 * day)
	require.NoError(t, sources.Save())
	var rows int64
	require.NoError(t, db.Model(&SourceSketch{}).Count(&rows).Error)
	assert.Zero(t, rows, "old data is deleted")
}

func TestCountSurvivesRestart(t *testing.T) {
	now := time.Now()
	db, dsn := openDB(t)
	first := newSources(t, db, &now)
	first.Add("192.0.2.1")
	require.NoError(t, first.Save())

	second := newSources(t, connect(t, dsn), &now)
	second.Add("192.0.2.1")
	second.Add("192.0.2.2")
	assert.Equal(t, 2, count(t, second, "24h"))
}

func TestEstimateIsClose(t *testing.T) {
	now := time.Now()
	db, _ := openDB(t)
	sources := newSources(t, db, &now)
	const addresses = 20000
	for i := range addresses {
		sources.Add(fmt.Sprintf("198.18.%d.%d", i/256, i%256))
	}
	assert.InEpsilon(t, addresses, count(t, sources, "30d"), 0.03)
}

func TestAddressesAreNotStored(t *testing.T) {
	now := time.Now()
	db, _ := openDB(t)
	sources := newSources(t, db, &now)
	sources.Add("192.0.2.1")
	require.NoError(t, sources.Save())
	var row SourceSketch
	require.NoError(t, db.First(&row).Error)
	assert.False(t, bytes.Contains(row.Sketch, []byte{192, 0, 2, 1}))

	// The same address looks different with another secret.
	other, _ := openDB(t)
	sources = newSources(t, other, &now)
	sources.Add("192.0.2.1")
	require.NoError(t, sources.Save())
	var otherRow SourceSketch
	require.NoError(t, other.First(&otherRow).Error)
	assert.NotEqual(t, row.Sketch, otherRow.Sketch)
}

func TestNothingIsLostWhenSavingFails(t *testing.T) {
	now := time.Now()
	db, _ := openDB(t)
	sources := newSources(t, db, &now)
	sources.Add("192.0.2.1")
	require.NoError(t, db.Migrator().RenameTable("source_sketches", "away"))
	require.Error(t, sources.Save())
	sources.Add("192.0.2.2")
	require.NoError(t, db.Migrator().RenameTable("away", "source_sketches"))
	assert.Equal(t, 2, count(t, sources, "24h"))
}

func TestAddWhileSaving(t *testing.T) {
	now := time.Now()
	db, _ := openDB(t)
	sources := newSources(t, db, &now)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for j := range 100 {
				sources.Add(fmt.Sprintf("192.0.%d.%d", i, j))
			}
		})
	}
	for range 5 {
		require.NoError(t, sources.Save())
	}
	wg.Wait()
	assert.InDelta(t, 400, count(t, sources, "24h"), 5)
}

func TestRunReportsAllWindows(t *testing.T) {
	now := time.Now()
	db, _ := openDB(t)
	sources := newSources(t, db, &now)
	sources.Add("192.0.2.1")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(errors.New("one round is enough")) //nolint:err113 // only here
	got := map[string]uint64{}
	sources.Run(ctx, func(window string, n uint64) { got[window] = n })
	assert.Equal(t, map[string]uint64{"24h": 1, "7d": 1, "30d": 1}, got)
}
