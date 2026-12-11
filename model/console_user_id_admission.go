package model

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"time"

	"github.com/QuantumNous/new-api/common"
)

const consoleIDMigrationAdvisoryKey int64 = 0x41435549444d4947

func ConsoleIDMaintenanceMode() bool {
	return os.Getenv("CONSOLE_USER_ID_MAINTENANCE") == "true"
}

func acquireConsoleIDMigrationAdmission(pool *sql.DB) error {
	maintenance := ConsoleIDMaintenanceMode()
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		if maintenance {
			return errors.New("user ID maintenance requires PostgreSQL")
		}
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if maxOpen := pool.Stats().MaxOpenConnections; maxOpen > 0 {
		pool.SetMaxOpenConns(maxOpen + 1)
	}
	connection, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	statement := "SELECT pg_try_advisory_lock_shared($1)"
	unlock := "SELECT pg_advisory_unlock_shared($1)"
	if maintenance {
		statement = "SELECT pg_try_advisory_lock($1)"
		unlock = "SELECT pg_advisory_unlock($1)"
	}
	var held bool
	err = connection.QueryRowContext(ctx, statement, consoleIDMigrationAdvisoryKey).Scan(&held)
	if err != nil || !held {
		_ = connection.Close()
		if err != nil {
			return err
		}
		return errors.New("Console writer admission is held by another process")
	}
	if !maintenance {
		var table sql.NullString
		err = connection.QueryRowContext(ctx, "SELECT to_regclass('console_user_id_migrations')::text").Scan(&table)
		var active bool
		if err == nil && table.Valid {
			err = connection.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM console_user_id_migrations WHERE phase <> $1)", ConsoleIDReleased).Scan(&active)
		}
		if err != nil || active {
			_, _ = connection.ExecContext(ctx, unlock, consoleIDMigrationAdvisoryKey)
			_ = connection.Close()
			if err != nil {
				return err
			}
			return errors.New("an incomplete user ID migration requires maintenance mode")
		}
	}
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		defer connection.Close()
		for range ticker.C {
			pingContext, cancelPing := context.WithTimeout(context.Background(), time.Second)
			err := connection.PingContext(pingContext)
			cancelPing()
			if err != nil {
				common.FatalLog("Console user ID writer admission connection lost")
				return
			}
		}
	}()
	return nil
}
