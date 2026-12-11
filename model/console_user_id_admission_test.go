package model

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

func TestConsoleAdmissionRejectsMaintenanceConfiguration(t *testing.T) {
	t.Setenv("CONSOLE_USER_ID_MAINTENANCE", "true")
	require.EqualError(t, InitDB(), "Console user ID maintenance is disabled in this build")
}

func TestConsoleAdmissionDurableRegistrationProtectsMixedVersions(t *testing.T) {
	dsn := os.Getenv("TEST_CONSOLE_ADMISSION_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TEST_CONSOLE_ADMISSION_POSTGRES_DSN to a disposable loopback PostgreSQL database")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", parsed.Hostname())
	require.Equal(t, "/acu_admission_fixture", parsed.Path)
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, pool.Close()) })
	require.False(t, db.Migrator().HasTable(&ConsoleIDWriterDrain{}))
	require.False(t, db.Migrator().HasTable(&ConsoleUserIDMigration{}))
	ctx := context.Background()
	legacy, err := pool.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, legacy.Close()) })

	var held bool
	require.NoError(t, legacy.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", consoleIDMigrationAdvisoryKey).Scan(&held))
	require.True(t, held)
	_, err = registerConsoleIDWriter(db, true)
	require.EqualError(t, err, "Console writer admission is held by another process")
	require.NoError(t, legacy.QueryRowContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey).Scan(&held))
	require.True(t, held)

	_, err = registerConsoleIDWriter(db, false)
	require.EqualError(t, err, "Console writer drain table is missing")

	require.NoError(t, legacy.QueryRowContext(ctx, "SELECT pg_try_advisory_lock_shared($1)", consoleIDMigrationAdvisoryKey).Scan(&held))
	require.True(t, held)
	writerID, err := registerConsoleIDWriter(db, true)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&ConsoleIDWriterDrain{})) })
	peerID, err := registerConsoleIDWriter(db, false)
	require.NoError(t, err)
	require.NoError(t, legacy.QueryRowContext(ctx, "SELECT pg_advisory_unlock_shared($1)", consoleIDMigrationAdvisoryKey).Scan(&held))
	require.True(t, held)

	require.NoError(t, legacy.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", consoleIDMigrationAdvisoryKey).Scan(&held))
	require.True(t, held, "no revised writer keeps a session lock")
	var blocked bool
	require.NoError(t, legacy.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM console_id_writer_drains)").Scan(&blocked))
	require.True(t, blocked, "the legacy maintenance process sees the committed receipt")
	require.NoError(t, legacy.QueryRowContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey).Scan(&held))
	require.True(t, held)

	previousDB, previousWriter := DB, consoleIDWriterID
	DB, consoleIDWriterID = db, writerID
	t.Cleanup(func() { DB, consoleIDWriterID = previousDB, previousWriter })
	require.NoError(t, ConfirmConsoleIDWriterDrain(ctx))
	var remaining []string
	require.NoError(t, db.Model(&ConsoleIDWriterDrain{}).Pluck("id", &remaining).Error)
	assert.Equal(t, []string{peerID}, remaining)

	require.NoError(t, db.Exec("CREATE TABLE console_user_id_migrations (phase text NOT NULL)").Error)
	t.Cleanup(func() { require.NoError(t, db.Migrator().DropTable(&ConsoleUserIDMigration{})) })
	require.NoError(t, db.Exec("INSERT INTO console_user_id_migrations VALUES (?)", ConsoleIDReserved).Error)
	_, err = registerConsoleIDWriter(db, false)
	require.EqualError(t, err, "an incomplete user ID migration prevents normal Console startup")
	require.NoError(t, db.Model(&ConsoleIDWriterDrain{}).Pluck("id", &remaining).Error)
	assert.Equal(t, []string{peerID}, remaining)
}
