package model

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

const ConsoleMigrationVersion = 1
const ConsoleMigrationMaxUsers = 100
const ConsoleMigrationMaxEvents = 10000

var (
	ErrConsoleMigrationInvalid     = errors.New("invalid migration package or selection")
	ErrConsoleMigrationConflict    = errors.New("migration mapping, target, or historical event conflicts")
	ErrConsoleMigrationUnsupported = errors.New("this migration requires a relational log database")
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
}

type ConsoleMigrationEvent struct {
	Key           string `gorm:"type:char(64);primaryKey"`
	Source        string `gorm:"type:char(32);not null"`
	SourceUserID  int    `gorm:"not null"`
	SourceEventID int    `gorm:"not null"`
	Kind          string `gorm:"type:varchar(16);not null"`
	Digest        string `gorm:"type:char(64);not null"`
	TargetUserID  int    `gorm:"index;not null"`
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
	for _, user := range users {
		if !migrationIdentifier(user.Username, 80) {
			user.Username = ""
		}
		result.Users = append(result.Users, ConsoleMigrationUser{ID: user.Id, Username: user.Username, Quota: user.Quota, Enabled: user.Status == common.UserStatusEnabled})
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
	explicit := false
	for _, target := range targets {
		if _, exists := users[target.SourceUserID]; !exists || seen[target.SourceUserID] || target.TargetUserID < 0 || target.TargetUserID > math.MaxInt32 {
			return nil, ErrConsoleMigrationInvalid
		}
		seen[target.SourceUserID] = true
		switch target.Mode {
		case "create":
			if target.TargetUserID == 1 || target.Balance != "copy" || !migrationIdentifier(target.Username, 80) {
				return nil, ErrConsoleMigrationInvalid
			}
			explicit = explicit || target.TargetUserID > 0
		case "merge":
			if target.TargetUserID <= 1 || target.Username != "" || target.Password != "" || (target.Balance != "keep" && target.Balance != "add") {
				return nil, ErrConsoleMigrationInvalid
			}
		default:
			return nil, ErrConsoleMigrationInvalid
		}
	}
	result := make([]ConsoleMigrationAccount, 0, len(targets))
	err := DB.WithContext(ctx).Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}).Transaction(func(tx *gorm.DB) error {
		if explicit && tx.Dialector.Name() == "postgres" {
			if err := tx.Exec("LOCK TABLE users IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
		}
		for _, target := range targets {
			var mapping ConsoleMigrationAccount
			lookup := tx.Where("source = ? AND source_user_id = ?", pkg.Source, target.SourceUserID)
			err := lockForUpdate(lookup).Take(&mapping).Error
			if err == nil {
				var user User
				if mapping.Mode != target.Mode || mapping.Balance != target.Balance || (target.TargetUserID != 0 && target.TargetUserID != mapping.TargetUserID) {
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
				if target.Password == "" || (sourceUser.Enabled && !common.PasswordLoginEnabled) {
					return ErrConsoleMigrationInvalid
				}
				user = User{Id: target.TargetUserID, Username: target.Username, DisplayName: target.Username, Password: target.Password,
					Role: common.RoleCommonUser, Status: common.UserStatusEnabled, Group: "default", Quota: sourceUser.Quota,
					AffCode: common.GetRandomString(16)}
				if !sourceUser.Enabled {
					user.Status = common.UserStatusDisabled
				}
				if err := common.Validate.Struct(&user); err != nil {
					return ErrConsoleMigrationInvalid
				}
				if err := user.prepareForInsert(tx); err != nil {
					return err
				}
				if err := insertConsoleMigrationUser(tx, &user); err != nil {
					return err
				}
			}
			mapping = ConsoleMigrationAccount{Source: pkg.Source, SourceUserID: sourceUser.ID, TargetUserID: user.Id, Mode: target.Mode, Balance: target.Balance, TargetAccount: migrationAccountFingerprint(user)}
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

func insertConsoleMigrationUser(tx *gorm.DB, user *User) error {
	var existing int64
	if err := tx.Unscoped().Model(&User{}).Where("username = ? OR id = ?", user.Username, user.Id).Count(&existing).Error; err != nil {
		return err
	}
	if existing > 0 {
		return ErrConsoleMigrationConflict
	}
	if user.Id == 0 {
		return tx.Create(user).Error
	}
	var sequence int64
	switch tx.Dialector.Name() {
	case "postgres":
		if err := tx.Raw("SELECT nextval(pg_get_serial_sequence('users', 'id'))").Scan(&sequence).Error; err != nil {
			return err
		}
		if int64(user.Id) < sequence {
			return ErrConsoleMigrationConflict
		}
		if err := tx.Exec("SELECT setval(pg_get_serial_sequence('users', 'id'), ?)", user.Id).Error; err != nil {
			return err
		}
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
		if int64(user.Id) <= sequence {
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
		if int64(user.Id) < sequence || int64(user.Id) <= highest {
			return ErrConsoleMigrationConflict
		}
	}
	return tx.Create(user).Error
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
