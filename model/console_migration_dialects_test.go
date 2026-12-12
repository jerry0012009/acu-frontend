package model

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestConsoleMigrationPostgresReservesIDsTransactionally(t *testing.T) {
	dsn := os.Getenv("CONSOLE_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set CONSOLE_MIGRATION_TEST_POSTGRES_DSN to an empty disposable PostgreSQL database")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	migrationTestInstance{db, db}.activate(t)
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	tx := db.WithContext(ctx)
	require.NoError(t, tx.AutoMigrate(&User{}, &ConsoleMigrationIdentity{}, &ConsoleMigrationAccount{}, &ConsoleMigrationEvent{}))
	require.NoError(t, tx.Create(&User{Username: "fixture-existing", AffCode: "existing-aff", Quota: 7}).Error)
	header := ConsoleMigrationHeader{1, strings.Repeat("a", 32), 500000}
	pkg := ConsoleMigrationUsers{header, []ConsoleMigrationUser{{ID: 2, Enabled: true}, {ID: 3, Enabled: true}}}
	selection := []ConsoleMigrationUserTarget{
		{SourceUserID: 2, TargetUserID: 42, Mode: "create", Balance: "copy", Username: "fixture-existing", Password: "LocalPassword!2329"},
		{SourceUserID: 3, TargetUserID: 21, Mode: "create", Balance: "copy", Username: "fixture-low", Password: "LocalPassword!2329"},
	}
	_, err = ImportConsoleMigrationUsers(ctx, pkg, selection)
	require.ErrorIs(t, err, ErrConsoleMigrationConflict)
	next := User{Username: "fixture-after-rollback", AffCode: "rollback-aff"}
	require.NoError(t, tx.Create(&next).Error)
	assert.Equal(t, 2, next.Id)
	selection[0].Username = "fixture-high"
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	require.NoError(t, db.Callback().Create().Before("gorm:create").Register("fixture:hold-explicit", func(tx *gorm.DB) {
		if user, ok := tx.Statement.Dest.(*User); ok && user.Id == 21 {
			close(entered)
			<-release
		}
	}))
	defer func() { _ = db.Callback().Create().Remove("fixture:hold-explicit") }()
	go func() { _, err := ImportConsoleMigrationUsers(ctx, pkg, selection); finished <- err }()
	select {
	case <-entered:
	case err := <-finished:
		t.Fatalf("explicit creation failed: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	updateCtx, stopUpdate := context.WithTimeout(ctx, 3*time.Second)
	updateErr := db.WithContext(updateCtx).Model(&User{}).Where("id = ?", 1).UpdateColumn("quota", 19).Error
	stopUpdate()
	automatic := make(chan error, 1)
	newUser := User{Username: "fixture-auto", AffCode: "automatic-aff"}
	go func() { automatic <- tx.Create(&newUser).Error }()
	close(release)
	require.NoError(t, updateErr)
	require.NoError(t, <-finished)
	require.NoError(t, <-automatic)
	assert.Equal(t, 43, newUser.Id)
	for id, username := range map[int]string{21: "fixture-low", 42: "fixture-high"} {
		var user User
		require.NoError(t, tx.First(&user, id).Error)
		assert.Equal(t, username, user.Username)
	}
	require.NoError(t, tx.Exec("ALTER SEQUENCE users_id_seq CACHE 5").Error)
	for index, requested := range []int{90, 91} {
		history := ConsoleMigrationUsers{header, []ConsoleMigrationUser{{ID: 10 + index, Enabled: true}}}
		created, err := ImportConsoleMigrationUsers(ctx, history, []ConsoleMigrationUserTarget{{SourceUserID: 10 + index, TargetUserID: requested,
			Mode: "create", Balance: "copy", Username: fmt.Sprintf("fixture-cache-%d", requested), Password: "LocalPassword!2329"}})
		require.NoError(t, err)
		assert.Equal(t, requested, created[0].TargetUserID)
	}
	var cacheSize int
	require.NoError(t, tx.Raw("SELECT seqcache FROM pg_sequence WHERE seqrelid = 'users_id_seq'::regclass").Scan(&cacheSize).Error)
	assert.Equal(t, 5, cacheSize)
	sequenceWriter := tx.Begin()
	require.NoError(t, sequenceWriter.Error)
	defer sequenceWriter.Rollback()
	require.NoError(t, sequenceWriter.Exec("ALTER SEQUENCE users_id_seq CACHE 5").Error)
	_, err = ImportConsoleMigrationUsers(ctx, ConsoleMigrationUsers{header, []ConsoleMigrationUser{{ID: 20, Enabled: true}}},
		[]ConsoleMigrationUserTarget{{SourceUserID: 20, TargetUserID: 100, Mode: "create", Balance: "copy", Username: "fixture-seq-lock", Password: "LocalPassword!2329"}})
	require.ErrorContains(t, err, "55P03")
}

func TestConsoleMigrationPostgres96KeepsAutomaticIDsAndMerges(t *testing.T) {
	dsn := os.Getenv("CONSOLE_MIGRATION_TEST_POSTGRES96_DSN")
	if dsn == "" {
		t.Skip("set CONSOLE_MIGRATION_TEST_POSTGRES96_DSN to a disposable PostgreSQL 9.6 database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	migrationTestInstance{db, db}.activate(t)
	common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
	var version int
	require.NoError(t, DB.Raw("SELECT current_setting('server_version_num')::integer").Scan(&version).Error)
	require.Less(t, version, 100000)
	require.NoError(t, DB.AutoMigrate(&User{}, &ConsoleMigrationAccount{}, &ConsoleMigrationIdentity{}, &ConsoleMigrationEvent{}))
	require.NoError(t, DB.Create(&User{Username: "fixture-root", AffCode: "legacy-root"}).Error)
	require.NoError(t, DB.Create(&User{Username: "fixture-merge", AffCode: "legacy-merge", Quota: 20, Role: common.RoleCommonUser}).Error)
	pkg := ConsoleMigrationUsers{ConsoleMigrationHeader{1, strings.Repeat("c", 32), 500000}, []ConsoleMigrationUser{{ID: 2, Enabled: true}, {ID: 3, Enabled: true, Quota: 5}}}
	targets := []ConsoleMigrationUserTarget{
		{SourceUserID: 2, TargetUserID: 42, Mode: "create", Balance: "copy", Username: "fixture-auto", Password: "LocalPassword!2329"},
		{SourceUserID: 3, TargetUserID: 2, Mode: "merge", Balance: "add"},
	}
	_, err = ImportConsoleMigrationUsers(context.Background(), pkg, targets)
	require.ErrorIs(t, err, ErrConsoleMigrationExplicitID)
	var merged User
	require.NoError(t, DB.First(&merged, 2).Error)
	assert.Equal(t, 20, merged.Quota)
	targets[0].TargetUserID = 0
	_, err = ImportConsoleMigrationUsers(context.Background(), pkg, targets)
	require.NoError(t, err)
	var created User
	require.NoError(t, DB.Where("username = ?", "fixture-auto").Take(&created).Error)
	assert.Equal(t, 3, created.Id)
	require.NoError(t, DB.First(&merged, 2).Error)
	assert.Equal(t, 25, merged.Quota)
}

func TestConsoleMigrationMySQLEmailBindingAllowsConcurrentWalletUpdate(t *testing.T) {
	dsn := os.Getenv("CONSOLE_MIGRATION_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set CONSOLE_MIGRATION_TEST_MYSQL_DSN to a disposable MySQL database")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	require.NoError(t, err)
	migrationTestInstance{db, db}.activate(t)
	common.SetMainDatabaseType(common.DatabaseTypeMySQL)
	require.NoError(t, DB.AutoMigrate(&User{}))
	var isolation string
	require.NoError(t, DB.Raw("SELECT @@transaction_isolation").Scan(&isolation).Error)
	require.Equal(t, "REPEATABLE-READ", isolation)
	binding := User{Username: "fixture-email-binding", AffCode: "email-binding"}
	wallet := User{Username: "fixture-wallet-update", AffCode: "wallet-update", Quota: 7}
	require.NoError(t, DB.Create(&binding).Error)
	require.NoError(t, DB.Create(&wallet).Error)
	entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	const callback = "fixture:hold-email-write"
	require.NoError(t, DB.Callback().Update().Before("gorm:update").Register(callback, func(tx *gorm.DB) {
		if user, ok := tx.Statement.Model.(*User); ok && user.Id == binding.Id {
			close(entered)
			<-release
		}
	}))
	defer func() { _ = DB.Callback().Update().Remove(callback) }()
	go func() { finished <- BindEmailToUser(&binding, "FreshLogin@example.test") }()
	select {
	case <-entered:
	case err := <-finished:
		t.Fatalf("email binding did not reach its update: %v", err)
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("email binding did not reach its update")
	}
	updateContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	updateErr := DB.WithContext(updateContext).Model(&User{}).Where("id = ?", wallet.Id).UpdateColumn("quota", 15).Error
	cancel()
	close(release)
	require.NoError(t, <-finished)
	require.NoError(t, updateErr)
	require.NoError(t, DB.First(&binding, binding.Id).Error)
	assert.Equal(t, "freshlogin@example.test", binding.Email)
	wallet.Username = "FreshLogin@example.test"
	assert.ErrorIs(t, wallet.Edit(false), ErrEmailAlreadyTaken)
	wallet.Username = "fixture-wallet-renamed"
	require.NoError(t, wallet.Edit(false))
	assert.Equal(t, 15, wallet.Quota)
}

func TestConsoleMigrationMySQLReceiptReplay(t *testing.T) {
	dsn := os.Getenv("CONSOLE_MIGRATION_TEST_MYSQL_DSN")
	postgresDSN := os.Getenv("CONSOLE_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" || postgresDSN == "" {
		t.Skip("set CONSOLE_MIGRATION_TEST_MYSQL_DSN and CONSOLE_MIGRATION_TEST_POSTGRES_DSN to disposable databases")
	}
	ctx := context.Background()
	for _, foundRows := range []bool{false, true} {
		t.Run(fmt.Sprint(foundRows), func(t *testing.T) {
			mysqlDB, err := gorm.Open(mysql.Open(fmt.Sprintf("%s&clientFoundRows=%t", dsn, foundRows)), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			postgresDB, err := gorm.Open(postgres.Open(postgresDSN), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
			require.NoError(t, err)
			migrationTestInstance{mysqlDB, mysqlDB}.activate(t)
			common.SetMainDatabaseType(common.DatabaseTypeMySQL)
			common.SetLogDatabaseType(common.DatabaseTypeMySQL)
			for _, db := range []*gorm.DB{mysqlDB, postgresDB} {
				require.NoError(t, db.AutoMigrate(&User{}, &QuotaData{}, &Log{}, &ConsoleMigrationIdentity{}, &ConsoleMigrationAccount{}, &ConsoleMigrationEvent{}, &ConsoleMigrationLogReceipt{}))
			}
			for _, detached := range []bool{false, true} {
				name := fmt.Sprintf("fixture-%t-%t", foundRows, detached)
				if detached {
					DB = postgresDB
					common.SetMainDatabaseType(common.DatabaseTypePostgreSQL)
				}
				user := User{Username: name, AffCode: name, Quota: 11}
				require.NoError(t, DB.Create(&user).Error)
				if user.Id == 1 {
					user = User{Username: name + "-user", AffCode: name + "-user", Quota: 11}
					require.NoError(t, DB.Create(&user).Error)
				}
				header := ConsoleMigrationHeader{1, fmt.Sprintf("%032x", user.Id+100), 500000}
				_, err := ImportConsoleMigrationUsers(ctx, ConsoleMigrationUsers{header, []ConsoleMigrationUser{{ID: 2, Enabled: true}}}, []ConsoleMigrationUserTarget{{SourceUserID: 2, TargetUserID: user.Id, Mode: "merge", Balance: "keep"}})
				require.NoError(t, err)
				history := ConsoleMigrationHistory{header, []ConsoleMigrationHistoryEvent{{ID: len(name), UserID: 2, At: 1700000000, Kind: consoleMigrationLog, Log: &ConsoleMigrationLogFields{Type: LogTypeConsume, Model: name, Quota: 7}}}}
				if detached {
					require.NoError(t, DB.Exec(`CREATE FUNCTION fail_migration_receipt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'synthetic commit failure'; END; $$`).Error)
					require.NoError(t, DB.Exec(`CREATE CONSTRAINT TRIGGER fail_migration_receipt AFTER INSERT ON console_migration_events DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION fail_migration_receipt()`).Error)
					_, err := ImportConsoleMigrationHistory(ctx, history)
					require.ErrorContains(t, err, "synthetic commit failure")
					require.NoError(t, DB.Exec("DROP TRIGGER fail_migration_receipt ON console_migration_events").Error)
					require.NoError(t, DB.Exec("DROP FUNCTION fail_migration_receipt()").Error)
				}
				for _, expected := range []int{1, 0} {
					imported, err := ImportConsoleMigrationHistory(ctx, history)
					require.NoError(t, err)
					assert.Equal(t, expected, imported)
				}
				var count int64
				require.NoError(t, LOG_DB.Model(&Log{}).Where("model_name = ?", name).Count(&count).Error)
				assert.EqualValues(t, 1, count)
				require.NoError(t, DB.Model(&QuotaData{}).Where("model_name = ?", name).Count(&count).Error)
				assert.EqualValues(t, 1, count)
			}
		})
	}
}
