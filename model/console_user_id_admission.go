package model

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
)

const consoleIDMigrationAdvisoryKey int64 = 0x41435549444d4947
const consoleAdmissionTimeout = time.Second
const consoleMaintenanceDrainID = "00000000-0000-0000-0000-000000000000"

var (
	errConsoleAdmissionHeld       = errors.New("Console writer admission is held by another process")
	errConsoleAdmissionLost       = errors.New("Console writer admission lock is missing")
	errConsoleAdmissionGeneration = errors.New("Console writer drain generation is missing")
	errConsoleAdmissionMigration  = errors.New("an incomplete user ID migration requires maintenance mode")
	errConsoleAdmissionDrains     = errors.New("Console has unconfirmed writer drains")
	consoleAdmission              *consoleIDAdmission
)

type ConsoleIDWriterDrain struct {
	ID        string `gorm:"type:char(36);primaryKey"`
	NodeName  string `gorm:"type:varchar(128);not null"`
	StartedAt int64  `gorm:"not null"`
}

type consoleIDAdmission struct {
	mu             sync.Mutex
	pool           *sql.DB
	conn           *sql.Conn
	backendPID     int
	work           *common.ConsoleWriterWork
	maintenance    bool
	maintenanceRun sync.Mutex
	writerID       string
	failures       int
	fencedAt       time.Time
	storage        atomic.Value
	cancel         context.CancelFunc
}

func ConsoleIDMaintenanceMode() bool {
	return os.Getenv("CONSOLE_USER_ID_MAINTENANCE") == "true"
}

func (admission *consoleIDAdmission) acquire(ctx context.Context, bootstrap bool) error {
	conn, err := admission.pool.Conn(ctx)
	if err != nil {
		return err
	}
	admission.conn = conn
	statement := "SELECT pg_backend_pid(), pg_try_advisory_lock_shared($1)"
	if admission.maintenance {
		statement = "SELECT pg_backend_pid(), pg_try_advisory_lock($1)"
	}
	var held bool
	if err := conn.QueryRowContext(ctx, statement, consoleIDMigrationAdvisoryKey).Scan(&admission.backendPID, &held); err != nil {
		return err
	}
	if !held {
		return errConsoleAdmissionHeld
	}
	if err := admission.checkBarrier(ctx, bootstrap); err != nil {
		return err
	}
	if bootstrap {
		if _, err := conn.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS console_id_writer_drains (
			id char(36) PRIMARY KEY, node_name varchar(128) NOT NULL, started_at bigint NOT NULL)`); err != nil {
			return err
		}
	}
	if !admission.maintenance {
		var maintenanceWriter bool
		if err := conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM console_id_writer_drains WHERE id=$1)",
			consoleMaintenanceDrainID).Scan(&maintenanceWriter); err != nil {
			return err
		}
		if maintenanceWriter {
			return errConsoleAdmissionDrains
		}
	}
	if admission.writerID != "" {
		return admission.checkOwnership(ctx)
	}
	return admission.register(ctx)
}

func (admission *consoleIDAdmission) checkBarrier(ctx context.Context, bootstrap bool) error {
	var blocked bool
	if admission.maintenance {
		if err := admission.conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM console_id_writer_drains)").Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return errConsoleAdmissionDrains
		}
		return nil
	}
	if bootstrap {
		var table sql.NullString
		if err := admission.conn.QueryRowContext(ctx, "SELECT to_regclass('console_user_id_migrations')::text").Scan(&table); err != nil {
			return err
		}
		if !table.Valid {
			return nil
		}
	}
	if err := admission.conn.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM console_user_id_migrations WHERE phase NOT IN ($1, $2, $3))",
		ConsoleIDReleased, ConsoleIDAborted, ConsoleIDPlanned).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return errConsoleAdmissionMigration
	}
	return nil
}

func (admission *consoleIDAdmission) checkOwnership(ctx context.Context) error {
	mode := "ShareLock"
	if admission.maintenance {
		mode = "ExclusiveLock"
	}
	var held, generation bool
	err := admission.conn.QueryRowContext(ctx, `SELECT pg_backend_pid()=$4 AND EXISTS (SELECT 1 FROM pg_locks WHERE pid=pg_backend_pid() AND granted
		AND locktype='advisory' AND classid=($1::bigint >> 32)::oid AND objid=($1::bigint & 4294967295)::oid
		AND objsubid=1 AND mode=$2), $3::text='' OR EXISTS (SELECT 1 FROM console_id_writer_drains WHERE id=$3::char(36))`,
		consoleIDMigrationAdvisoryKey, mode, admission.writerID, admission.backendPID).Scan(&held, &generation)
	if err != nil {
		return err
	}
	if !held {
		return errConsoleAdmissionLost
	}
	if !generation {
		return errConsoleAdmissionGeneration
	}
	return nil
}

func (admission *consoleIDAdmission) register(ctx context.Context) error {
	admission.writerID = uuid.NewString()
	if admission.maintenance {
		admission.writerID = consoleMaintenanceDrainID
	}
	_, err := admission.conn.ExecContext(ctx, "INSERT INTO console_id_writer_drains (id, node_name, started_at) VALUES ($1, $2, $3)",
		admission.writerID, common.NodeName, common.GetTimestamp())
	return err
}

func (admission *consoleIDAdmission) confirmDrain(ctx context.Context) error {
	if admission.writerID == "" {
		return nil
	}
	if admission.conn == nil {
		return errConsoleAdmissionLost
	}
	if err := admission.checkOwnership(ctx); err != nil {
		return err
	}
	if _, err := admission.conn.ExecContext(ctx, "DELETE FROM console_id_writer_drains WHERE id=$1", admission.writerID); err != nil {
		return err
	}
	admission.writerID = ""
	return nil
}

func (admission *consoleIDAdmission) discard() {
	if admission.conn != nil {
		_ = admission.conn.Raw(func(any) error { return driver.ErrBadConn })
		_ = admission.conn.Close()
		admission.conn = nil
	}
}

func consoleAdmissionErrorClass(err error) string {
	var networkError net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &networkError) && networkError.Timeout():
		return "timeout"
	case errors.Is(err, driver.ErrBadConn), errors.Is(err, sql.ErrConnDone):
		return "connection_lost"
	case errors.Is(err, errConsoleAdmissionLost):
		return "lock_lost"
	case errors.Is(err, errConsoleAdmissionHeld), errors.Is(err, errConsoleAdmissionDrains):
		return "maintenance_barrier"
	case errors.Is(err, errConsoleAdmissionGeneration):
		return "generation_missing"
	case errors.Is(err, errConsoleAdmissionMigration):
		return "migration_pending"
	}
	var sqlError interface{ SQLState() string }
	if errors.As(err, &sqlError) {
		return "postgres_" + sqlError.SQLState()
	}
	return "database_error"
}

func (admission *consoleIDAdmission) fence(err error, elapsed time.Duration) {
	admission.work.SetFenced(true)
	admission.failures++
	if admission.failures == 1 {
		admission.fencedAt = time.Now()
		admission.storage.Store("checking")
	}
	if admission.failures == 1 || admission.failures%30 == 0 {
		common.SysError(fmt.Sprintf("Console writer admission fenced class=%s elapsed=%s consecutive=%d", consoleAdmissionErrorClass(err), elapsed, admission.failures))
	}
}

func (admission *consoleIDAdmission) probe(ctx context.Context, logs *sql.DB) {
	admission.mu.Lock()
	defer admission.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	started := time.Now()
	probeCtx, cancel := context.WithTimeout(ctx, consoleAdmissionTimeout)
	var err error
	switch {
	case admission.conn != nil:
		err = admission.checkOwnership(probeCtx)
	case admission.maintenance:
		err = errConsoleAdmissionLost
	default:
		err = admission.acquire(probeCtx, false)
	}
	cancel()
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		admission.fence(err, time.Since(started))
		if !admission.maintenance || errors.Is(err, errConsoleAdmissionLost) || errors.Is(err, errConsoleAdmissionGeneration) {
			admission.discard()
		}
	}
	storage := "readable"
	if admission.failures > 0 {
		readCtx, cancelRead := context.WithTimeout(ctx, consoleAdmissionTimeout)
		if readErr := admission.pool.PingContext(readCtx); readErr != nil {
			storage = "primary_unavailable"
		}
		cancelRead()
	}
	if storage == "readable" && logs != admission.pool {
		logCtx, cancelLogs := context.WithTimeout(ctx, consoleAdmissionTimeout)
		logErr := logs.PingContext(logCtx)
		cancelLogs()
		if logErr != nil {
			storage = "logs_unavailable"
			if err == nil {
				admission.fence(logErr, time.Since(started))
			}
		}
	}
	if storage != admission.storage.Load() {
		common.SysLog("Console writer admission storage=" + storage)
		admission.storage.Store(storage)
	}
	if err == nil && storage == "readable" && admission.failures > 0 && ctx.Err() == nil {
		verifyCtx, cancelVerify := context.WithTimeout(ctx, consoleAdmissionTimeout)
		if !admission.maintenance {
			err = admission.checkBarrier(verifyCtx, false)
		}
		if err == nil {
			err = admission.checkOwnership(verifyCtx)
		}
		cancelVerify()
		if err != nil || ctx.Err() != nil {
			if err != nil && ctx.Err() == nil {
				admission.fence(err, time.Since(started))
				if !admission.maintenance {
					admission.discard()
				}
			}
			return
		}
		common.SysLog(fmt.Sprintf("Console writer admission recovered elapsed=%s consecutive=%d", time.Since(admission.fencedAt), admission.failures))
		admission.failures = 0
		admission.work.SetFenced(false)
	}
}

func acquireConsoleIDMigrationAdmission(pool *sql.DB) error {
	maintenance := ConsoleIDMaintenanceMode()
	if !common.UsingMainDatabase(common.DatabaseTypePostgreSQL) {
		if maintenance {
			return errors.New("user ID maintenance requires PostgreSQL")
		}
		return nil
	}
	if maxOpen := pool.Stats().MaxOpenConnections; maxOpen > 0 {
		pool.SetMaxOpenConns(maxOpen + 1)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	admission := &consoleIDAdmission{pool: pool, maintenance: maintenance, work: &common.ConsoleWriters}
	bootstrap := !maintenance && common.IsMasterNode && os.Getenv("SKIP_AUTO_MIGRATE") != "true"
	if err := admission.acquire(ctx, bootstrap); err != nil {
		admission.discard()
		return fmt.Errorf("Console writer admission startup failed: %s", consoleAdmissionErrorClass(err))
	}
	consoleAdmission = admission
	return nil
}

func StartConsoleIDAdmission() error {
	admission := consoleAdmission
	if admission == nil {
		return nil
	}
	logs, err := LOG_DB.DB()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), consoleAdmissionTimeout)
	defer cancel()
	if admission.maintenance {
		if err := admission.confirmDrain(ctx); err != nil {
			return fmt.Errorf("Console maintenance startup drain failed: %s", consoleAdmissionErrorClass(err))
		}
	}
	admission.probe(context.Background(), logs)
	monitorCtx, stop := context.WithCancel(context.Background())
	admission.cancel = stop
	go func() {
		ticker := time.NewTicker(consoleAdmissionTimeout)
		defer ticker.Stop()
		for {
			select {
			case <-monitorCtx.Done():
				return
			case <-ticker.C:
				admission.probe(monitorCtx, logs)
			}
		}
	}()
	return nil
}

func ConsoleIDAdmissionStorage() string {
	if consoleAdmission != nil {
		if storage, ok := consoleAdmission.storage.Load().(string); ok {
			return storage
		}
	}
	return "checking"
}

func BeginConsoleIDMaintenanceWork() (func(), bool) {
	admission := consoleAdmission
	if admission == nil || !admission.maintenance {
		return nil, false
	}
	admission.maintenanceRun.Lock()
	admission.mu.Lock()
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), consoleAdmissionTimeout)
	var err error
	if admission.failures > 0 || admission.conn == nil {
		admission.mu.Unlock()
		admission.maintenanceRun.Unlock()
		cancel()
		return nil, false
	}
	err = admission.checkOwnership(ctx)
	if err == nil && admission.writerID == "" {
		err = admission.register(ctx)
	}
	cancel()
	if err != nil {
		admission.fence(err, time.Since(started))
		admission.mu.Unlock()
		admission.maintenanceRun.Unlock()
		return nil, false
	}
	admission.mu.Unlock()
	return func() {
		defer admission.maintenanceRun.Unlock()
		admission.mu.Lock()
		defer admission.mu.Unlock()
		started := time.Now()
		ctx, cancel := context.WithTimeout(context.Background(), consoleAdmissionTimeout)
		defer cancel()
		if err := admission.confirmDrain(ctx); err != nil {
			admission.fence(err, time.Since(started))
		}
	}, true
}

func ConfirmConsoleIDWriterDrain(ctx context.Context) error {
	admission := consoleAdmission
	if admission == nil {
		return nil
	}
	admission.mu.Lock()
	defer admission.mu.Unlock()
	if admission.cancel != nil {
		admission.cancel()
	}
	if err := admission.confirmDrain(ctx); err != nil {
		return fmt.Errorf("Console writer drain confirmation failed: %s", consoleAdmissionErrorClass(err))
	}
	return nil
}

func closeConsoleIDAdmission() {
	if admission := consoleAdmission; admission != nil {
		if admission.cancel != nil {
			admission.cancel()
		}
		admission.mu.Lock()
		defer admission.mu.Unlock()
		admission.discard()
	}
}
