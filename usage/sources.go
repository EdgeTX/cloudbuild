// Package usage estimates how many different users there are, without keeping
// a list of them.
package usage

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/axiomhq/hyperloglog"
	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/database"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	// ipv6SitePrefix is what an internet provider gives to one connection at
	// least. Devices pick new addresses within it all the time.
	ipv6SitePrefix = 64

	secretSize   = 32
	hoursPerDay  = 24
	saveInterval = time.Minute
	// longestWindow is how long data is kept.
	longestWindow = 30 * hoursPerDay * time.Hour
)

// Windows are the periods that are counted, all of them until now.
var Windows = map[string]time.Duration{
	"24h": hoursPerDay * time.Hour,
	"7d":  7 * hoursPerDay * time.Hour,
	"30d": longestWindow,
}

// SourceSketch is a HyperLogLog sketch of the addresses seen within an hour. It
// is enough to tell how many there were, but doesn't contain them.
type SourceSketch struct {
	Hour   int64 `gorm:"primaryKey;autoIncrement:false"` // since 1970
	Sketch []byte
}

func (SourceSketch) TableName() string {
	return "source_sketches"
}

// SourceSecret is mixed into all addresses, so that a sketch alone can't be used
// to check whether an address is part of it.
type SourceSecret struct {
	ID     int64 `gorm:"primaryKey;autoIncrement:false"`
	Secret []byte
}

func (SourceSecret) TableName() string {
	return "source_secrets"
}

// Sources counts different source addresses.
type Sources struct {
	db     *gorm.DB
	secret []byte
	now    func() time.Time

	mu      sync.Mutex
	unsaved map[int64]*hyperloglog.Sketch // by hour
}

func NewSources(db *gorm.DB) (*Sources, error) {
	secret := make([]byte, secretSize)
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	// The first secret stays, as sketches can only be merged if all use the same.
	row := SourceSecret{ID: 1, Secret: secret}
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return nil, fmt.Errorf("failed to create the secret: %w", err)
	}
	var stored SourceSecret
	if err := db.First(&stored, 1).Error; err != nil {
		return nil, fmt.Errorf("failed to read the secret: %w", err)
	}
	return &Sources{
		db:      db,
		secret:  stored.Secret,
		now:     time.Now,
		unsaved: map[int64]*hyperloglog.Sketch{},
	}, nil
}

func NewSourcesFromConfig(c *config.CloudbuildOpts) (*Sources, error) {
	db, err := database.New(c.DatabaseDSN)
	if err != nil {
		return nil, err
	}
	return NewSources(db)
}

func hourOf(t time.Time) int64 {
	return t.Unix() / int64(time.Hour/time.Second)
}

// Add counts an address. Invalid ones are ignored.
func (sources *Sources) Add(address string) {
	addr, err := netip.ParseAddr(address)
	if err != nil {
		return
	}
	addr = addr.Unmap().WithZone("")
	if addr.Is6() {
		site, err := addr.Prefix(ipv6SitePrefix)
		if err != nil {
			return
		}
		addr = site.Addr()
	}
	mac := hmac.New(sha256.New, sources.secret)
	mac.Write(addr.AsSlice())
	hash := binary.BigEndian.Uint64(mac.Sum(nil))

	sources.mu.Lock()
	defer sources.mu.Unlock()
	hour := hourOf(sources.now())
	sketch, ok := sources.unsaved[hour]
	if !ok {
		sketch = hyperloglog.New14()
		sources.unsaved[hour] = sketch
	}
	sketch.InsertHash(hash)
}

// Save writes what has been added to the database, and deletes old data.
func (sources *Sources) Save() error {
	sources.mu.Lock()
	unsaved := sources.unsaved
	sources.unsaved = map[int64]*hyperloglog.Sketch{}
	sources.mu.Unlock()

	var errs []error
	for hour, sketch := range unsaved {
		if err := sources.merge(hour, sketch); err != nil {
			errs = append(errs, err, sources.putBack(hour, sketch))
		}
	}
	oldest := hourOf(sources.now().Add(-longestWindow))
	errs = append(errs, sources.db.Where("hour < ?", oldest).Delete(&SourceSketch{}).Error)
	return errors.Join(errs...)
}

// merge adds a sketch to the one in the database.
func (sources *Sources) merge(hour int64, sketch *hyperloglog.Sketch) error {
	return sources.db.Transaction(func(tx *gorm.DB) error {
		var rows []SourceSketch
		err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("hour = ?", hour).Find(&rows).Error
		if err != nil {
			return err
		}
		sum := sketch.Clone()
		if err := mergeRows(sum, rows); err != nil {
			return err
		}
		data, err := sum.MarshalBinary()
		if err != nil {
			return err
		}
		return tx.Save(&SourceSketch{Hour: hour, Sketch: data}).Error
	})
}

// putBack keeps a sketch that couldn't be saved for the next time.
func (sources *Sources) putBack(hour int64, sketch *hyperloglog.Sketch) error {
	sources.mu.Lock()
	defer sources.mu.Unlock()
	if newer, ok := sources.unsaved[hour]; ok {
		return newer.Merge(sketch)
	}
	sources.unsaved[hour] = sketch
	return nil
}

func mergeRows(sum *hyperloglog.Sketch, rows []SourceSketch) error {
	for i := range rows {
		sketch := hyperloglog.New14()
		if err := sketch.UnmarshalBinary(rows[i].Sketch); err != nil {
			return fmt.Errorf("damaged sketch of hour %d: %w", rows[i].Hour, err)
		}
		if err := sum.Merge(sketch); err != nil {
			return err
		}
	}
	return nil
}

// Count estimates how many different addresses have been saved within the last
// hours, including the current one. The error is about 1%.
func (sources *Sources) Count(window time.Duration) (uint64, error) {
	var rows []SourceSketch
	if err := sources.db.Where("hour > ?", hourOf(sources.now().Add(-window))).Find(&rows).Error; err != nil {
		return 0, err
	}
	sum := hyperloglog.New14()
	if err := mergeRows(sum, rows); err != nil {
		return 0, err
	}
	return sum.Estimate(), nil
}

// Run saves regularly and reports the numbers, until ctx is done.
func (sources *Sources) Run(ctx context.Context, report func(window string, count uint64)) {
	for {
		if err := sources.Save(); err != nil {
			log.Errorf("failed to save the number of sources: %s", err)
		}
		for name, window := range Windows {
			count, err := sources.Count(window)
			if err != nil {
				log.Errorf("failed to count the sources: %s", err)
				continue
			}
			report(name, count)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(saveInterval):
		}
	}
}

func init() {
	database.RegisterModels(&SourceSketch{}, &SourceSecret{})
}
