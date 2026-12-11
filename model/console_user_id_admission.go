package model

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const consoleIDMigrationAdvisoryKey int64 = 0x41435549444d4947

type ConsoleIDWriterDrain struct {
	ID        string `gorm:"type:char(36);primaryKey"`
	NodeName  string `gorm:"type:varchar(128);not null"`
	StartedAt int64  `gorm:"not null"`
}

func ConsoleIDMaintenanceMode() bool {
	return os.Getenv("CONSOLE_USER_ID_MAINTENANCE") == "true"
}

var consoleIDWriterID string

func ConfirmConsoleIDWriterDrain(ctx context.Context) error {
	if consoleIDWriterID == "" {
		return nil
	}
	return DB.WithContext(ctx).Delete(&ConsoleIDWriterDrain{}, "id = ?", consoleIDWriterID).Error
}

func registerConsoleIDWriter(db *gorm.DB, allowBootstrap bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	writer := ConsoleIDWriterDrain{ID: uuid.NewString(), NodeName: common.NodeName, StartedAt: common.GetTimestamp()}
	err := db.WithContext(ctx).Session(&gorm.Session{Logger: db.Logger.LogMode(logger.Silent)}).Transaction(func(tx *gorm.DB) error {
		var held bool
		if err := tx.Raw("SELECT pg_try_advisory_xact_lock_shared(?)", consoleIDMigrationAdvisoryKey).Scan(&held).Error; err != nil {
			return errors.New("Console writer admission query failed")
		}
		if !held {
			return errors.New("Console writer admission is held by another process")
		}
		var migrations, drains sql.NullString
		if err := tx.Raw("SELECT to_regclass('console_user_id_migrations')::text, to_regclass('console_id_writer_drains')::text").Row().Scan(&migrations, &drains); err != nil {
			return errors.New("Console writer admission tables could not be verified")
		}
		if migrations.Valid {
			var active bool
			if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM console_user_id_migrations WHERE phase NOT IN (?, ?, ?))",
				ConsoleIDReleased, ConsoleIDAborted, ConsoleIDPlanned).Scan(&active).Error; err != nil {
				return errors.New("Console user ID migration state could not be verified")
			}
			if active {
				return errors.New("an incomplete user ID migration prevents normal Console startup")
			}
		}
		if !drains.Valid {
			if !allowBootstrap {
				return errors.New("Console writer drain table is missing")
			}
			if err := tx.Migrator().CreateTable(&ConsoleIDWriterDrain{}); err != nil {
				return errors.New("Console writer drain table could not be initialized")
			}
		}
		if err := tx.Create(&writer).Error; err != nil {
			return errors.New("Console writer drain could not be registered")
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	return writer.ID, nil
}
