package processor

import (
	"database/sql"
	"time"

	"github.com/edgetx/cloudbuild/config"
	"github.com/edgetx/cloudbuild/database"
	uuid "github.com/satori/go.uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	HeartbeatInterval = time.Second * 10
	Timeout           = time.Second * 30
)

type WorkerModel struct {
	ID       uuid.UUID `gorm:"type:uuid;primary_key;"`
	Hostname string    `gorm:"index:worker_hostname_idx"`
	// Diagnostics holds the last Diagnostics snapshot reported by the worker.
	Diagnostics datatypes.JSON
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (WorkerModel) TableName() string {
	return "workers"
}

func (base *WorkerModel) BeforeCreate(db *gorm.DB) error {
	base.ID = uuid.NewV4()
	return nil
}

type WorkerDB struct {
	db *gorm.DB
}

func NewWorkerDB(c *config.CloudbuildOpts) *WorkerDB {
	return &WorkerDB{db: newDB(c)}
}

func (w *WorkerDB) List() (*[]WorkerModel, error) {
	var workers []WorkerModel
	err := w.db.Find(&workers).Error
	return &workers, err
}

func newDB(c *config.CloudbuildOpts) *gorm.DB {
	db, err := database.New(c.DatabaseDSN)
	if err != nil {
		panic(err)
	}
	return db
}

// Heartbeat records that a worker is alive. The diagnostics are optional.
func (w *WorkerDB) Heartbeat(name string, diagnostics []byte) error {
	var workers []WorkerModel
	if err := w.db.Where("hostname = ?", name).Limit(1).Find(&workers).Error; err != nil {
		return err
	}
	worker := WorkerModel{Hostname: name}
	if len(workers) > 0 {
		worker = workers[0]
	}
	if len(diagnostics) > 0 {
		worker.Diagnostics = diagnostics
	}
	return w.db.Save(&worker).Error
}

func GarbageCollector(c *config.CloudbuildOpts) {
	db := newDB(c)
	for {
		db.Where(
			"updated_at < @updatedAt",
			sql.Named("updatedAt", time.Now().Add(-Timeout)),
		).Delete(&WorkerModel{})
		time.Sleep(HeartbeatInterval)
	}
}

func init() {
	database.RegisterModels(
		&WorkerModel{},
	)
}
