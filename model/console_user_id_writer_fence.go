package model

import (
	"context"
	"errors"
	"os"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func CheckConsoleIDWriterConfiguration(ctx context.Context) error {
	primary, primaryType, err := chooseDB("SQL_DSN", false)
	if err != nil || primaryType != common.DatabaseTypePostgreSQL {
		return errors.New("Console primary writer check requires PostgreSQL")
	}
	pool, err := primary.DB()
	if err != nil {
		return err
	}
	defer pool.Close()
	logs := primary
	if os.Getenv("LOG_SQL_DSN") != "" {
		var logType common.DatabaseType
		logs, logType, err = chooseDB("LOG_SQL_DSN", true)
		if err != nil || logType != common.DatabaseTypePostgreSQL {
			return errors.New("Console log writer check requires PostgreSQL")
		}
		pool, err := logs.DB()
		if err != nil {
			return err
		}
		defer pool.Close()
	}
	return verifyConsoleIDWriterFences(ctx, primary, logs)
}

func verifyConsoleIDWriterFences(ctx context.Context, primary, logs *gorm.DB) error {
	required := []string{"console_user_id_migrations", "console_id_writer_drains", "users", "tasks", "midjourneys", "passkey_credentials", "tokens"}
	if primary == logs {
		return verifyConsoleIDWriterFence(ctx, primary, append(required, "logs", "console_migration_log_receipts"))
	}
	if err := verifyConsoleIDWriterFence(ctx, primary, required); err != nil {
		return errors.New("Console primary writer fence is unavailable")
	}
	if err := verifyConsoleIDWriterFence(ctx, logs, []string{"logs", "console_migration_log_receipts"}); err != nil {
		return errors.New("Console log writer fence is unavailable")
	}
	return nil
}

func verifyConsoleIDWriterFence(ctx context.Context, db *gorm.DB, required []string) error {
	if db.Dialector.Name() != "postgres" {
		return ErrConsoleMigrationUnsupported
	}
	var enabled bool
	query := `SELECT (current_schema()='public' AND current_setting('acu.console_user_id_writer',true)='v1'
	  AND EXISTS (SELECT 1 FROM public.console_id_writer_fence WHERE singleton AND enabled)
	  AND (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	    WHERE n.nspname='public' AND c.relkind='r' AND c.relname IN ?) = ?
	  AND NOT EXISTS (SELECT 1 FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace
	    WHERE n.nspname='public' AND c.relkind='r' AND c.relname<>'console_id_writer_fence'
	    AND NOT EXISTS (SELECT 1 FROM pg_trigger t WHERE t.tgrelid=c.oid AND t.tgname='console_id_writer_guard'
	      AND t.tgenabled='A' AND t.tgfoid=to_regprocedure('public.console_check_id_writer()')))) IS TRUE`
	if err := db.WithContext(ctx).Session(&gorm.Session{Logger: db.Logger.LogMode(logger.Silent)}).
		Raw(query, required, len(required)).Scan(&enabled).Error; err != nil {
		return err
	}
	if !enabled {
		return ErrConsoleMigrationUnsupported
	}
	return nil
}
