package model

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func consoleAdmissionFixture(t *testing.T) (primary, logs *sql.DB) {
	t.Helper()
	dsn := os.Getenv("TEST_CONSOLE_ADMISSION_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set TEST_CONSOLE_ADMISSION_POSTGRES_DSN to a disposable loopback PostgreSQL fixture")
	}
	parsed, err := url.Parse(dsn)
	require.NoError(t, err)
	require.Equal(t, "127.0.0.1", parsed.Hostname())
	require.Equal(t, "/acu_admission_fixture", parsed.Path)
	primary, err = sql.Open("pgx", parsed.String())
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, primary.Close()) })
	parsed.Path = "/acu_admission_logs"
	logs, err = sql.Open("pgx", parsed.String())
	require.NoError(t, err)
	t.Cleanup(func() { _ = logs.Close() })
	for _, statement := range []string{
		"CREATE TABLE console_id_writer_drains (id char(36) PRIMARY KEY, node_name varchar(128) NOT NULL, started_at bigint NOT NULL)",
		"CREATE TABLE console_user_id_migrations (phase varchar(16) NOT NULL)",
		"CREATE TABLE fixture_wallet (id bigint PRIMARY KEY, balance bigint NOT NULL)",
		"INSERT INTO fixture_wallet VALUES (91, 100)",
	} {
		_, err := primary.Exec(statement)
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		_, err := primary.Exec("DROP TABLE IF EXISTS fixture_wallet, console_user_id_migrations, console_id_writer_drains")
		assert.NoError(t, err)
	})
	_, err = logs.Exec("CREATE TABLE fixture_settlements (receipt text PRIMARY KEY, user_id bigint NOT NULL)")
	require.NoError(t, err)
	t.Cleanup(func() {
		db, err := sql.Open("pgx", parsed.String())
		if assert.NoError(t, err) {
			defer db.Close()
			_, err := db.Exec("DROP TABLE fixture_settlements")
			assert.NoError(t, err)
		}
	})
	return primary, logs
}

func startAdmissionFixture(t *testing.T, pool *sql.DB, maintenance bool) *consoleIDAdmission {
	t.Helper()
	admission := &consoleIDAdmission{pool: pool, work: &common.ConsoleWriterWork{}, maintenance: maintenance}
	t.Cleanup(admission.discard)
	require.NoError(t, admission.acquire(context.Background(), false))
	return admission
}

func expectLegacyMaintenanceBlocked(t *testing.T, pool *sql.DB) {
	t.Helper()
	ctx := context.Background()
	connection, err := pool.Conn(ctx)
	require.NoError(t, err)
	defer connection.Close()
	var held bool
	require.NoError(t, connection.QueryRowContext(ctx, "SELECT pg_try_advisory_lock($1)", consoleIDMigrationAdvisoryKey).Scan(&held))
	if !held {
		return
	}
	defer func() {
		_, err := connection.ExecContext(ctx, "SELECT pg_advisory_unlock($1)", consoleIDMigrationAdvisoryKey)
		assert.NoError(t, err)
	}()
	var blocked bool
	require.NoError(t, connection.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM console_id_writer_drains)").Scan(&blocked))
	assert.True(t, blocked, "legacy maintenance must refuse a live writer's drain row")
}

func terminateAdmissionFixture(t *testing.T, admission *consoleIDAdmission) {
	t.Helper()
	var pid int
	require.NoError(t, admission.conn.QueryRowContext(context.Background(), "SELECT pg_backend_pid()").Scan(&pid))
	var terminated bool
	require.NoError(t, admission.pool.QueryRow("SELECT pg_terminate_backend($1, 5000)", pid).Scan(&terminated))
	require.True(t, terminated)
}

func TestConsoleAdmissionTimeoutFencesNewWorkUntilSameGenerationRecovers(t *testing.T) {
	primary, logs := consoleAdmissionFixture(t)
	admission := startAdmissionFixture(t, primary, false)
	ctx := context.Background()
	busy, err := primary.Begin()
	require.NoError(t, err)
	t.Cleanup(func() { _ = busy.Rollback() })
	_, err = busy.Exec("LOCK console_id_writer_drains IN ACCESS EXCLUSIVE MODE")
	require.NoError(t, err)
	admission.probe(ctx, logs)
	assert.Equal(t, "readable", admission.storage.Load())
	assert.False(t, admission.work.Begin())
	require.NoError(t, busy.Rollback())
	admission.probe(ctx, logs)
	require.True(t, admission.work.Begin())
	admission.work.Done()
	expectLegacyMaintenanceBlocked(t, primary)
}

func TestConsoleAdmissionBootstrapsFreshPostgresBeforeMasterMigrations(t *testing.T) {
	primary, _ := consoleAdmissionFixture(t)
	_, err := primary.Exec("DROP TABLE console_id_writer_drains, console_user_id_migrations")
	require.NoError(t, err)
	admission := &consoleIDAdmission{pool: primary, work: &common.ConsoleWriterWork{}}
	t.Cleanup(admission.discard)
	require.NoError(t, admission.acquire(context.Background(), true))
	expectLegacyMaintenanceBlocked(t, primary)
}

func TestConsoleAdmissionLostSessionFencesCompetitorsAndKeepsInFlightSettlement(t *testing.T) {
	primary, logs := consoleAdmissionFixture(t)
	admission := startAdmissionFixture(t, primary, false)
	blue := startAdmissionFixture(t, primary, false)
	worker := startAdmissionFixture(t, primary, false)
	ctx := context.Background()
	require.True(t, admission.work.Begin())
	terminateAdmissionFixture(t, admission)
	admission.probe(ctx, logs)
	assert.False(t, admission.work.Begin())
	require.NoError(t, blue.confirmDrain(ctx))
	blue.discard()
	require.NoError(t, worker.confirmDrain(ctx))
	worker.discard()
	expectLegacyMaintenanceBlocked(t, primary)
	maintenance := &consoleIDAdmission{pool: primary, maintenance: true}
	require.ErrorIs(t, maintenance.acquire(ctx, false), errConsoleAdmissionDrains)
	maintenance.discard()
	_, err := primary.Exec("UPDATE fixture_wallet SET balance=balance-9 WHERE id=91")
	require.NoError(t, err)
	_, err = logs.Exec("INSERT INTO fixture_settlements VALUES ('in-flight-receipt', 91)")
	require.NoError(t, err)
	admission.work.Done()
	admission.probe(ctx, logs)
	require.True(t, admission.work.Begin())
	_, err = logs.Exec("INSERT INTO fixture_settlements VALUES ('in-flight-receipt', 91) ON CONFLICT DO NOTHING")
	require.NoError(t, err)
	admission.work.Done()
	var balance, count int
	require.NoError(t, primary.QueryRow("SELECT balance FROM fixture_wallet WHERE id=91").Scan(&balance))
	require.NoError(t, logs.QueryRow("SELECT count(*) FROM fixture_settlements WHERE user_id=91").Scan(&count))
	assert.Equal(t, 91, balance)
	assert.Equal(t, 1, count)
}

func TestConsoleAdmissionRecoveryRequiresMigrationAndStorageBarriers(t *testing.T) {
	primary, logs := consoleAdmissionFixture(t)
	admission := startAdmissionFixture(t, primary, false)
	ctx := context.Background()
	terminateAdmissionFixture(t, admission)
	admission.probe(ctx, logs)
	_, err := primary.Exec("INSERT INTO console_user_id_migrations VALUES ('reserved')")
	require.NoError(t, err)
	admission.probe(ctx, logs)
	assert.False(t, admission.work.Begin())
	_, err = primary.Exec("UPDATE console_user_id_migrations SET phase='released'")
	require.NoError(t, err)
	require.NoError(t, logs.Close())
	admission.probe(ctx, logs)
	assert.Equal(t, "logs_unavailable", admission.storage.Load())
	assert.False(t, admission.work.Begin())
	admission.probe(ctx, primary)
	require.True(t, admission.work.Begin())
	admission.work.Done()
	terminateAdmissionFixture(t, admission)
	admission.probe(ctx, primary)
	_, err = primary.Exec("DELETE FROM console_id_writer_drains WHERE id=$1", admission.writerID)
	require.NoError(t, err)
	admission.probe(ctx, primary)
	assert.False(t, admission.work.Begin(), "recovery cannot silently register a replacement generation")
}

func TestConsoleAdmissionKeepsGateClosedIfRecoverySessionDiesDuringStorageCheck(t *testing.T) {
	primary, logs := consoleAdmissionFixture(t)
	admission := startAdmissionFixture(t, primary, false)
	ctx := context.Background()
	terminateAdmissionFixture(t, admission)
	admission.probe(ctx, logs)
	logs.SetMaxOpenConns(1)
	busy, err := logs.Conn(ctx)
	require.NoError(t, err)
	t.Cleanup(func() { _ = busy.Close() })
	probeDone := make(chan struct{})
	go func() {
		defer close(probeDone)
		admission.probe(ctx, logs)
	}()
	t.Cleanup(func() { <-probeDone })
	var replacementPID int
	require.Eventually(t, func() bool {
		return primary.QueryRow(`SELECT pid FROM pg_locks WHERE locktype='advisory' AND granted AND mode='ShareLock'
			AND classid=($1::bigint >> 32)::oid AND objid=($1::bigint & 4294967295)::oid AND objsubid=1`,
			consoleIDMigrationAdvisoryKey).Scan(&replacementPID) == nil
	}, time.Second, 10*time.Millisecond)
	var terminated bool
	require.NoError(t, primary.QueryRow("SELECT pg_terminate_backend($1, 5000)", replacementPID).Scan(&terminated))
	require.True(t, terminated)
	require.NoError(t, busy.Close())
	<-probeDone
	assert.False(t, admission.work.Begin())
	admission.probe(ctx, logs)
	require.True(t, admission.work.Begin())
	admission.work.Done()
}

func TestConsoleAdmissionDetectsIndependentLogOutageWhileHealthy(t *testing.T) {
	primary, logs := consoleAdmissionFixture(t)
	admission := startAdmissionFixture(t, primary, false)
	ctx := context.Background()
	require.NoError(t, logs.Close())
	admission.probe(ctx, logs)
	assert.Equal(t, "logs_unavailable", admission.storage.Load())
	assert.False(t, admission.work.Begin())
	admission.probe(ctx, primary)
	require.True(t, admission.work.Begin())
	admission.work.Done()
}

func TestConsoleAdmissionMaintenanceLossLeavesInFlightBarrier(t *testing.T) {
	primary, logs := consoleAdmissionFixture(t)
	maintenance := startAdmissionFixture(t, primary, true)
	ctx := context.Background()
	require.NoError(t, maintenance.confirmDrain(ctx))
	previous := consoleAdmission
	consoleAdmission = maintenance
	t.Cleanup(func() { consoleAdmission = previous })
	finish, allowed := BeginConsoleIDMaintenanceWork()
	require.True(t, allowed)
	terminateAdmissionFixture(t, maintenance)
	maintenance.probe(ctx, logs)
	expectLegacyMaintenanceBlocked(t, primary)
	normal := &consoleIDAdmission{pool: primary}
	t.Cleanup(normal.discard)
	require.ErrorIs(t, normal.acquire(ctx, false), errConsoleAdmissionDrains)
	_, err := logs.Exec("INSERT INTO fixture_settlements VALUES ('maintenance-in-flight', 91)")
	require.NoError(t, err)
	finish()
	assert.False(t, maintenance.work.Begin())
}
