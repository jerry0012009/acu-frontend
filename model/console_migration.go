package model

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const ConsoleMigrationVersion = 1
const ConsoleMigrationMaxUsers = 100
const ConsoleMigrationMaxBytes = 8 << 20

var (
	ErrConsoleMigrationInvalid     = errors.New("invalid migration package or selection")
	ErrConsoleMigrationConflict    = errors.New("migration mapping, target, or historical event conflicts")
	ErrConsoleMigrationUnsupported = errors.New("this migration requires a relational log database")
	ErrConsoleMigrationExplicitID  = errors.New("explicit target IDs require PostgreSQL 10 or newer")
	migrationSourcePattern         = regexp.MustCompile(`^[a-f0-9]{32}$`)
	migrationIdentifierPattern     = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}_.:/+ -]*$`)
	migrationSecretPattern         = regexp.MustCompile(`(?i)(sk-[a-z0-9_-]{8,}|gh[pousr]_[a-z0-9_]{8,}|bearer[ :]|eyJ[a-z0-9_-]{8,}\.|[A-Za-z0-9_-]{40,})`)
)

type ConsoleMigrationIdentity struct {
	Id     int    `gorm:"primaryKey;autoIncrement:false"`
	Source string `gorm:"type:char(32);not null"`
}

type ConsoleMigrationAccount struct {
	Source        string `json:"-" gorm:"type:char(32);primaryKey"`
	SourceUserID  int    `json:"source_user_id" gorm:"primaryKey;autoIncrement:false"`
	TargetUserID  int    `json:"target_user_id" gorm:"index;not null"`
	Mode          string `json:"-" gorm:"type:varchar(8);not null"`
	Balance       string `json:"-" gorm:"type:varchar(8);not null"`
	TargetAccount string `json:"-" gorm:"type:char(64);not null"`
	Snapshot      string `json:"-" gorm:"type:text"`
}

type ConsoleMigrationEvent struct {
	Key            string `gorm:"type:char(64);primaryKey"`
	Source         string `gorm:"type:char(32);not null"`
	SourceUserID   int    `gorm:"not null"`
	SourceEventID  int    `gorm:"not null"`
	Kind           string `gorm:"type:varchar(16);not null"`
	Digest         string `gorm:"type:char(64);not null"`
	TargetUserID   int    `gorm:"index;not null"`
	FlowAttributed bool
}

type ConsoleMigrationHeader struct {
	Version      int     `json:"version"`
	Source       string  `json:"source"`
	QuotaPerUnit float64 `json:"quota_per_unit"`
}

type ConsoleMigrationUser struct {
	ID       int    `json:"id"`
	Username string `json:"username,omitempty"`
	Quota    int    `json:"quota"`
	Enabled  bool   `json:"enabled"`
}

func (user *ConsoleMigrationUser) UnmarshalJSON(data []byte) error {
	var fields struct {
		ID       int    `json:"id"`
		Username string `json:"username"`
		Quota    *int   `json:"quota"`
		Enabled  *bool  `json:"enabled"`
	}
	if err := common.DecodeStrictJson(bytes.NewReader(data), &fields); err != nil {
		return err
	}
	if fields.Quota == nil || fields.Enabled == nil {
		return ErrConsoleMigrationInvalid
	}
	*user = ConsoleMigrationUser{ID: fields.ID, Username: fields.Username, Quota: *fields.Quota, Enabled: *fields.Enabled}
	return nil
}

type ConsoleMigrationUsers struct {
	ConsoleMigrationHeader
	Users []ConsoleMigrationUser `json:"users"`
}

type ConsoleMigrationUserTarget struct {
	SourceUserID int    `json:"source_user_id"`
	TargetUserID int    `json:"target_user_id"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	Mode         string `json:"mode"`
	Balance      string `json:"balance"`
}

func consoleMigrationHeader(ctx context.Context) (ConsoleMigrationHeader, error) {
	db := DB.WithContext(ctx)
	var identity ConsoleMigrationIdentity
	err := db.First(&identity, 1).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		var random [16]byte
		if _, err = rand.Read(random[:]); err != nil {
			return ConsoleMigrationHeader{}, err
		}
		identity = ConsoleMigrationIdentity{Id: 1, Source: hex.EncodeToString(random[:])}
		if err = db.Clauses(clause.OnConflict{DoNothing: true}).Create(&identity).Error; err != nil {
			return ConsoleMigrationHeader{}, err
		}
		err = db.First(&identity, 1).Error
	}
	return ConsoleMigrationHeader{ConsoleMigrationVersion, identity.Source, common.QuotaPerUnit}, err
}

func validateConsoleMigrationSource(ctx context.Context, header ConsoleMigrationHeader) error {
	if header.Version != ConsoleMigrationVersion || !migrationSourcePattern.MatchString(header.Source) || header.QuotaPerUnit != common.QuotaPerUnit || header.QuotaPerUnit <= 0 {
		return ErrConsoleMigrationInvalid
	}
	local, err := consoleMigrationHeader(ctx)
	if err != nil {
		return err
	}
	if header.Source == local.Source {
		return ErrConsoleMigrationInvalid
	}
	return nil
}

func validateConsoleMigrationIDs(ids []int) error {
	if len(ids) == 0 || len(ids) > ConsoleMigrationMaxUsers {
		return ErrConsoleMigrationInvalid
	}
	seen := make(map[int]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || id > math.MaxInt32 || seen[id] {
			return ErrConsoleMigrationInvalid
		}
		seen[id] = true
	}
	return nil
}

func migrationIdentifier(value string, maxBytes int) bool {
	return value != "" && len(value) <= maxBytes && strings.TrimSpace(value) == value &&
		migrationIdentifierPattern.MatchString(value) && !migrationSecretPattern.MatchString(value)
}

func ExportConsoleMigrationUsers(ctx context.Context, ids []int) (ConsoleMigrationUsers, error) {
	var result ConsoleMigrationUsers
	if err := validateConsoleMigrationIDs(ids); err != nil {
		return result, err
	}
	header, err := consoleMigrationHeader(ctx)
	if err != nil {
		return result, err
	}
	result.ConsoleMigrationHeader = header
	var users []User
	if err := DB.WithContext(ctx).Select("id", "username", "quota", "status").Where("id IN ? AND role = ?", ids, common.RoleCommonUser).Order("id").Find(&users).Error; err != nil {
		return result, err
	}
	if len(users) != len(ids) {
		return result, ErrConsoleMigrationConflict
	}
	sourceIDs, err := consoleMigrationSourceUserIDs(ctx, ids)
	if err != nil {
		return result, err
	}
	for _, user := range users {
		if !migrationIdentifier(user.Username, 80) {
			user.Username = ""
		}
		result.Users = append(result.Users, ConsoleMigrationUser{ID: sourceIDs[user.Id], Username: user.Username, Quota: user.Quota, Enabled: user.Status == common.UserStatusEnabled})
	}
	return result, nil
}

func ImportConsoleMigrationUsers(ctx context.Context, pkg ConsoleMigrationUsers, targets []ConsoleMigrationUserTarget) ([]ConsoleMigrationAccount, error) {
	if err := validateConsoleMigrationSource(ctx, pkg.ConsoleMigrationHeader); err != nil {
		return nil, err
	}
	if len(pkg.Users) == 0 || len(pkg.Users) > ConsoleMigrationMaxUsers || len(targets) != len(pkg.Users) {
		return nil, ErrConsoleMigrationInvalid
	}
	users := make(map[int]ConsoleMigrationUser, len(pkg.Users))
	ids := make([]int, 0, len(pkg.Users))
	for _, user := range pkg.Users {
		if user.Quota < 0 || user.Quota > math.MaxInt32 {
			return nil, ErrConsoleMigrationInvalid
		}
		users[user.ID] = user
		ids = append(ids, user.ID)
	}
	if err := validateConsoleMigrationIDs(ids); err != nil {
		return nil, err
	}
	seen := make(map[int]bool, len(targets))
	explicit := make(map[int]bool)
	names := make(map[string]bool)
	prepared := make(map[int]User)
	snapshots := make(map[int]string)
	for _, target := range targets {
		if _, exists := users[target.SourceUserID]; !exists || seen[target.SourceUserID] || target.TargetUserID < 0 || target.TargetUserID > math.MaxInt32 {
			return nil, ErrConsoleMigrationInvalid
		}
		seen[target.SourceUserID] = true
		sourceUser := users[target.SourceUserID]
		switch target.Mode {
		case "create":
			name := strings.ToLower(target.Username)
			if target.TargetUserID == 1 || target.TargetUserID == math.MaxInt32 || target.Balance != "copy" || !migrationIdentifier(target.Username, 80) ||
				names[name] || (target.TargetUserID != 0 && explicit[target.TargetUserID]) || target.Password == "" || (sourceUser.Enabled && !common.PasswordLoginEnabled) {
				return nil, ErrConsoleMigrationInvalid
			}
			names[name] = true
			explicit[target.TargetUserID] = true
			user := User{Id: target.TargetUserID, Username: target.Username, DisplayName: target.Username, Password: target.Password,
				Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: sourceUser.Quota, AffCode: common.GetRandomString(16)}
			if !sourceUser.Enabled {
				user.Status = common.UserStatusDisabled
			}
			if err := common.Validate.Struct(&user); err != nil {
				return nil, ErrConsoleMigrationInvalid
			}
			var err error
			if user.Password, err = common.Password2Hash(user.Password); err != nil {
				return nil, err
			}
			prepared[sourceUser.ID] = user
		case "merge":
			if target.TargetUserID <= 1 || target.Username != "" || target.Password != "" || (target.Balance != "keep" && target.Balance != "add") {
				return nil, ErrConsoleMigrationInvalid
			}
		default:
			return nil, ErrConsoleMigrationInvalid
		}
		snapshot, err := common.Marshal(struct {
			Quota    int    `json:"quota"`
			Enabled  bool   `json:"enabled"`
			Username string `json:"requested_username,omitempty"`
			UserID   int    `json:"requested_user_id"`
		}{sourceUser.Quota, sourceUser.Enabled, target.Username, target.TargetUserID})
		if err != nil {
			return nil, err
		}
		snapshots[sourceUser.ID] = string(snapshot)
	}
	targets = append([]ConsoleMigrationUserTarget(nil), targets...)
	sort.Slice(targets, func(left, right int) bool { return targets[left].SourceUserID < targets[right].SourceUserID })
	result := make([]ConsoleMigrationAccount, 0, len(targets))
	err := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Transaction(func(tx *gorm.DB) error {
		if err := lockForUpdate(tx).Select("id").First(&ConsoleMigrationIdentity{}, 1).Error; err != nil {
			return err
		}
		var pending []ConsoleMigrationUserTarget
		for _, target := range targets {
			var mapping ConsoleMigrationAccount
			lookup := tx.Where("source = ? AND source_user_id = ?", pkg.Source, target.SourceUserID)
			err := lockForUpdate(lookup).Take(&mapping).Error
			if err == nil {
				var user User
				if mapping.Mode != target.Mode || mapping.Balance != target.Balance || mapping.Snapshot != snapshots[target.SourceUserID] ||
					(target.TargetUserID != 0 && target.TargetUserID != mapping.TargetUserID) {
					return ErrConsoleMigrationConflict
				}
				if err := lockForUpdate(tx).Select("id", "role", "aff_code", "created_at").First(&user, mapping.TargetUserID).Error; err != nil || !mapping.matches(user) {
					return ErrConsoleMigrationConflict
				}
				result = append(result, mapping)
				continue
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			pending = append(pending, target)
		}
		sort.SliceStable(pending, func(left, right int) bool {
			priority := func(target ConsoleMigrationUserTarget) int {
				switch {
				case target.Mode == "merge":
					return 0
				case target.TargetUserID != 0:
					return 1
				default:
					return 2
				}
			}
			leftPriority, rightPriority := priority(pending[left]), priority(pending[right])
			if leftPriority != rightPriority {
				return leftPriority < rightPriority
			}
			return pending[left].TargetUserID < pending[right].TargetUserID
		})
		var lowestID, highestID int
		for _, target := range pending {
			if target.Mode == "create" && target.TargetUserID > 0 {
				if lowestID == 0 {
					lowestID = target.TargetUserID
				}
				highestID = target.TargetUserID
			}
		}
		for _, target := range pending {
			if target.Mode == "create" && target.TargetUserID == lowestID && lowestID != 0 {
				if err := reserveConsoleMigrationUserIDs(tx, lowestID, highestID); err != nil {
					return err
				}
			}
			sourceUser := users[target.SourceUserID]
			var user User
			if target.Mode == "merge" {
				if err := lockForUpdate(tx).First(&user, target.TargetUserID).Error; err != nil || user.Role != common.RoleCommonUser {
					return ErrConsoleMigrationConflict
				}
				if user.AffCode == "" {
					user.AffCode = common.GetRandomString(16)
					if err := tx.Model(&user).UpdateColumn("aff_code", user.AffCode).Error; err != nil {
						return err
					}
				}
				if target.Balance == "add" {
					updated := tx.Model(&User{}).Where("id = ? AND quota <= ? AND role = ?", user.Id, math.MaxInt32-sourceUser.Quota, common.RoleCommonUser).
						UpdateColumn("quota", gorm.Expr("quota + ?", sourceUser.Quota))
					if updated.Error != nil {
						return updated.Error
					}
					if updated.RowsAffected != 1 && sourceUser.Quota != 0 {
						return ErrConsoleMigrationConflict
					}
				}
			} else {
				user = prepared[sourceUser.ID]
				var existing int64
				if err := tx.Unscoped().Model(&User{}).Where("username = ? OR id = ? OR email = ?", user.Username, user.Id, NormalizeEmail(user.Username)).Count(&existing).Error; err != nil {
					return err
				}
				if existing > 0 {
					return ErrConsoleMigrationConflict
				}
				if err := tx.Create(&user).Error; err != nil {
					return err
				}
			}
			if err := checkConsoleMigrationHistoryOwner(tx, pkg.Source, sourceUser.ID, user.Id); err != nil {
				return err
			}
			mapping := ConsoleMigrationAccount{Source: pkg.Source, SourceUserID: sourceUser.ID, TargetUserID: user.Id, Mode: target.Mode, Balance: target.Balance,
				TargetAccount: migrationAccountFingerprint(user), Snapshot: snapshots[sourceUser.ID]}
			if err := tx.Create(&mapping).Error; err != nil {
				return err
			}
			result = append(result, mapping)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	for _, mapping := range result {
		if err := InvalidateUserCache(mapping.TargetUserID); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func reserveConsoleMigrationUserIDs(tx *gorm.DB, lowestID, highestID int) error {
	var sequence int64
	switch tx.Dialector.Name() {
	case "postgres":
		var version int
		if err := tx.Raw("SELECT current_setting('server_version_num')::integer").Scan(&version).Error; err != nil {
			return err
		}
		if version < 100000 {
			return ErrConsoleMigrationExplicitID
		}
		var name string
		if err := tx.Raw("SELECT pg_get_serial_sequence('users', 'id')").Scan(&name).Error; err != nil {
			return err
		}
		if name == "" {
			return ErrConsoleMigrationConflict
		}
		var cacheSize int64
		if err := tx.Raw("SELECT seqcache FROM pg_sequence WHERE seqrelid = CAST(? AS regclass)", name).Scan(&cacheSize).Error; err != nil {
			return err
		}
		var lockTimeout string
		if err := tx.Raw("SELECT current_setting('lock_timeout')").Scan(&lockTimeout).Error; err != nil {
			return err
		}
		if err := tx.Exec("SET LOCAL lock_timeout = '2s'").Error; err != nil {
			return err
		}
		if cacheSize < 1 {
			return ErrConsoleMigrationConflict
		}
		if err := tx.Exec("ALTER SEQUENCE " + name + " CACHE " + strconv.FormatInt(cacheSize, 10)).Error; err != nil {
			return err
		}
		var state struct {
			LastValue int64
			IsCalled  bool
		}
		if err := tx.Raw("SELECT last_value, is_called FROM " + name).Scan(&state).Error; err != nil {
			return err
		}
		if int64(lowestID) < state.LastValue || (int64(lowestID) == state.LastValue && state.IsCalled) {
			return ErrConsoleMigrationConflict
		}
		if err := tx.Exec("ALTER SEQUENCE " + name + " RESTART WITH " + strconv.Itoa(highestID+1)).Error; err != nil {
			return err
		}
		return tx.Exec("SELECT set_config('lock_timeout', ?, true)", lockTimeout).Error
	case "sqlite":
		if err := tx.Raw("SELECT COALESCE(MAX(id), 0) FROM users").Scan(&sequence).Error; err != nil {
			return err
		}
		if tx.Migrator().HasTable("sqlite_sequence") {
			var current int64
			if err := tx.Raw("SELECT COALESCE(MAX(seq), 0) FROM sqlite_sequence WHERE name = ?", "users").Scan(&current).Error; err != nil {
				return err
			}
			sequence = max(sequence, current)
		}
		if int64(lowestID) <= sequence {
			return ErrConsoleMigrationConflict
		}
	case "mysql":
		var highest int64
		if err := tx.Raw("SELECT COALESCE(MAX(id), 0) FROM users").Scan(&highest).Error; err != nil {
			return err
		}
		if err := tx.Raw("SELECT AUTO_INCREMENT FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = 'users'").Scan(&sequence).Error; err != nil {
			return err
		}
		if int64(lowestID) < sequence || int64(lowestID) <= highest {
			return ErrConsoleMigrationConflict
		}
	}
	return nil
}

func migrationAccountFingerprint(user User) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%d:%d:%s", user.Id, user.CreatedAt, user.AffCode))))
}

func (mapping ConsoleMigrationAccount) matches(user User) bool {
	return user.Role == common.RoleCommonUser && mapping.TargetAccount == migrationAccountFingerprint(user)
}

func consoleMigrationEventKey(source, kind string, id int) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d", source, kind, id))))
}
