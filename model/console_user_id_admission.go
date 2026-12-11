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
const consoleIDMaintenanceDrainID = "00000000-0000-0000-0000-000000000000"

type ConsoleIDWriterDrain struct {
	ID        string `gorm:"type:char(36);primaryKey"`
	NodeName  string `gorm:"type:varchar(128);not null"`
	StartedAt int64  `gorm:"not null"`
}

func ConsoleIDMaintenanceMode() bool {
	return os.Getenv("CONSOLE_USER_ID_MAINTENANCE") == "true"
}

var consoleIDWriterID string
var consoleIDMaintenanceConn *sql.Conn

func ConfirmConsoleIDWriterDrain(ctx context.Context) error {
	if consoleIDWriterID == "" {
		return nil
	}
	if consoleIDMaintenanceConn != nil {
		if _, err := consoleIDMaintenanceConn.ExecContext(ctx, "DELETE FROM console_id_writer_drains WHERE id = $1", consoleIDWriterID); err != nil {
			return err
		}
		var unlocked bool
		if err := consoleIDMaintenanceConn.QueryRowContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey).Scan(&unlocked); err != nil {
			return err
		}
		if !unlocked {
			return errors.New("Console maintenance writer lock was not held")
		}
		if err := consoleIDMaintenanceConn.Close(); err != nil {
			return err
		}
		consoleIDMaintenanceConn = nil
		consoleIDWriterID = ""
		return nil
	}
	return DB.WithContext(ctx).Delete(&ConsoleIDWriterDrain{}, "id = ?", consoleIDWriterID).Error
}

func registerConsoleIDWriter(db *gorm.DB, allowBootstrap bool) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if ConsoleIDMaintenanceMode() {
		pool, err := db.DB()
		if err != nil {
			return "", err
		}
		connection, err := pool.Conn(ctx)
		if err != nil {
			return "", err
		}
		var held bool
		if err := connection.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", consoleIDMigrationAdvisoryKey).Scan(&held); err != nil {
			_ = connection.Close()
			return "", errors.New("Console maintenance admission query failed")
		}
		if !held {
			_ = connection.Close()
			return "", errors.New("Console writer admission is held by another process")
		}
		var drains sql.NullString
		if err := connection.QueryRowContext(ctx, "SELECT to_regclass('console_id_writer_drains')::text").Scan(&drains); err != nil || !drains.Valid {
			_, _ = connection.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey)
			_ = connection.Close()
			return "", errors.New("Console writer drain table could not be verified")
		}
		var active bool
		if err := connection.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM console_id_writer_drains)").Scan(&active); err != nil || active {
			_, _ = connection.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey)
			_ = connection.Close()
			if err != nil {
				return "", errors.New("Console writer drains could not be verified")
			}
			return "", errors.New("Console has unconfirmed writer drains")
		}
		writer := ConsoleIDWriterDrain{ID: consoleIDMaintenanceDrainID, NodeName: common.NodeName, StartedAt: common.GetTimestamp()}
		if err := connection.QueryRowContext(ctx, "SELECT to_regclass('console_user_id_migrations')::text").Scan(&drains); err != nil || !drains.Valid {
			_, _ = connection.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey)
			_ = connection.Close()
			return "", errors.New("Console user ID migration table could not be verified")
		}
		if _, err := connection.ExecContext(ctx, "INSERT INTO console_id_writer_drains (id, node_name, started_at) VALUES ($1, $2, $3)", writer.ID, writer.NodeName, writer.StartedAt); err != nil {
			_, _ = connection.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey)
			_ = connection.Close()
			return "", errors.New("Console maintenance writer drain could not be registered")
		}
		consoleIDMaintenanceConn = connection
		return writer.ID, nil
	}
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
		var maintenance bool
		if err := tx.Raw("SELECT EXISTS (SELECT 1 FROM console_id_writer_drains WHERE id = ?)", consoleIDMaintenanceDrainID).Scan(&maintenance).Error; err != nil {
			return errors.New("Console maintenance state could not be verified")
		}
		if maintenance {
			return errors.New("Console maintenance is active")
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
