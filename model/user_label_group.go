package model

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const userLabelGroupsOption = "ConsoleUserLabelGroups"

var (
	ErrInvalidUserLabelGroup = errors.New("invalid user label group")
	ErrUserLabelGroupExists  = errors.New("user label group already exists")
	ErrUserLabelGroupMissing = errors.New("user label group does not exist")
	ErrUserLabelNotAllowed   = errors.New("cannot change the label of this user")
)

// UserLabelGroups is an admin-only catalog and its user assignments, stored
// together so catalog changes and assignments can commit atomically.
type UserLabelGroups struct {
	Names       []string          `json:"names"`
	Assignments map[string]string `json:"assignments,omitempty"`
}

func loadUserLabelGroups(db *gorm.DB) (UserLabelGroups, error) {
	groups := UserLabelGroups{Names: []string{}, Assignments: map[string]string{}}
	var row Option
	err := db.Where(clause.Eq{Column: "key", Value: userLabelGroupsOption}).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return groups, nil
	}
	if err != nil {
		return groups, err
	}
	err = common.UnmarshalJsonStr(row.Value, &groups)
	return groups, err
}

func GetUserLabelGroups() (UserLabelGroups, error) {
	return loadUserLabelGroups(DB)
}

func userLabelIdentity(user *User) string {
	identity := strconv.Itoa(user.Id) + ":" + user.AffCode
	if user.AffCode == "" {
		identity += ":" + strconv.FormatInt(user.CreatedAt, 10)
	}
	return identity
}

func (groups UserLabelGroups) LabelFor(user *User) string {
	return groups.Assignments[userLabelIdentity(user)]
}

func editUserLabelGroups(tx *gorm.DB, edit func(*UserLabelGroups) error) error {
	row := Option{Key: userLabelGroupsOption, Value: `{"names":[]}`}
	if err := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return err
	}
	groups, err := loadUserLabelGroups(lockForUpdate(tx))
	if err != nil {
		return err
	}
	if err := edit(&groups); err != nil {
		return err
	}
	value, err := common.Marshal(groups)
	if err != nil {
		return err
	}
	return tx.Model(&row).Update("value", string(value)).Error
}

// ChangeUserLabelGroup creates (empty previous), renames, or removes (empty name)
// one group. Removing a group clears its assignments.
func ChangeUserLabelGroup(previous, name string) error {
	name = strings.TrimSpace(name)
	if (name == "" && previous == "") || utf8.RuneCountInString(name) > 40 ||
		strings.ContainsFunc(name, unicode.IsControl) {
		return ErrInvalidUserLabelGroup
	}
	return DB.Transaction(func(tx *gorm.DB) error {
		return editUserLabelGroups(tx, func(groups *UserLabelGroups) error {
			if previous != "" && !slices.Contains(groups.Names, previous) {
				return ErrUserLabelGroupMissing
			}
			if name != "" && name != previous && slices.Contains(groups.Names, name) {
				return ErrUserLabelGroupExists
			}
			if previous == "" {
				if len(groups.Names) >= 100 {
					return ErrInvalidUserLabelGroup
				}
				groups.Names = append(groups.Names, name)
			} else {
				index := slices.Index(groups.Names, previous)
				if name == "" {
					groups.Names = slices.Delete(groups.Names, index, index+1)
				} else {
					groups.Names[index] = name
				}
				for identity, label := range groups.Assignments {
					if label != previous {
						continue
					}
					if name == "" {
						delete(groups.Assignments, identity)
					} else {
						groups.Assignments[identity] = name
					}
				}
			}
			return nil
		})
	})
}

func moveUserLabelGroup(tx *gorm.DB, user *User, newID int) error {
	groups, err := loadUserLabelGroups(tx)
	if err != nil || groups.LabelFor(user) == "" {
		return err
	}
	return editUserLabelGroups(tx, func(groups *UserLabelGroups) error {
		oldIdentity := userLabelIdentity(user)
		if label, ok := groups.Assignments[oldIdentity]; ok {
			moved := *user
			moved.Id = newID
			groups.Assignments[userLabelIdentity(&moved)] = label
			delete(groups.Assignments, oldIdentity)
		}
		return nil
	})
}

func AssignUserLabelGroup(userID, actorRole int, name string) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		var user User
		if err := lockForUpdate(tx).Select("id", "role", "aff_code", "created_at").First(&user, userID).Error; err != nil {
			return err
		}
		if actorRole != common.RoleRootUser && actorRole <= user.Role {
			return ErrUserLabelNotAllowed
		}
		return editUserLabelGroups(tx, func(groups *UserLabelGroups) error {
			identity := userLabelIdentity(&user)
			if name == "" {
				delete(groups.Assignments, identity)
			} else if slices.Contains(groups.Names, name) {
				groups.Assignments[identity] = name
			} else {
				return ErrUserLabelGroupMissing
			}
			return nil
		})
	})
}
