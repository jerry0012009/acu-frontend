package model

import (
	"fmt"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func insertUsersForPaginationTest(t *testing.T, total int) {
	t.Helper()
	for id := 1; id <= total; id++ {
		user := &User{
			Id:          id,
			Username:    fmt.Sprintf("user%02d", id),
			Password:    "password123",
			DisplayName: fmt.Sprintf("User %02d", id),
			Email:       fmt.Sprintf("user%02d@example.com", id),
			Role:        common.RoleCommonUser,
			Status:      common.UserStatusEnabled,
			Group:       "default",
			AffCode:     fmt.Sprintf("aff%02d", id),
		}
		require.NoError(t, DB.Create(user).Error)
	}
}

func collectUserIDs(users []*User) []int {
	ids := make([]int, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.Id)
	}
	return ids
}

func TestGetAllUsersSortsBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	pageOne, total, err := GetAllUsers(&common.PageInfo{Page: 1, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20}, collectUserIDs(pageOne))

	pageTwo, total, err := GetAllUsers(&common.PageInfo{Page: 2, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}, collectUserIDs(pageTwo))

	pageThree, total, err := GetAllUsers(&common.PageInfo{Page: 3, PageSize: 20}, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{41, 42}, collectUserIDs(pageThree))
}

func TestSearchUsersSortsBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	users, total, err := SearchUsers("user", "", nil, nil, 20, 20, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	assert.Equal(t, []int{21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31, 32, 33, 34, 35, 36, 37, 38, 39, 40}, collectUserIDs(users))
}

func TestUserPagesSortByCreationTimeWithLegacyAccountsLast(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 6)
	for id, createdAt := range []any{300, 200, 200, 100, 0, nil} {
		require.NoError(t, DB.Model(&User{}).Where("id = ?", id+1).Update("created_at", createdAt).Error)
	}
	for pageIndex, want := range [][]int{{1, 3}, {2, 4}, {6, 5}} {
		pageInfo := &common.PageInfo{Page: pageIndex + 1, PageSize: 2}
		listed, total, err := GetAllUsers(pageInfo)
		require.NoError(t, err)
		assert.Equal(t, int64(6), total)
		assert.Equal(t, want, collectUserIDs(listed))

		filtered, total, err := SearchUsers("user", "default", nil, nil, pageInfo.GetStartIdx(), pageInfo.GetPageSize(), NewUserSortOptions("created_at", "desc"))
		require.NoError(t, err)
		assert.Equal(t, int64(6), total)
		assert.Equal(t, want, collectUserIDs(filtered))
	}
}

func TestSearchUsersPrioritizesExactUsernameBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	for id := 1; id <= 25; id++ {
		require.NoError(t, DB.Model(&User{}).Where("id = ?", id).Update("username", fmt.Sprintf("x-user%02d", id)).Error)
	}
	require.NoError(t, DB.Model(&User{}).Where("id = ?", 42).Update("username", "x").Error)

	users, total, err := SearchUsers("x", "", nil, nil, 0, 20, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(42), total)
	require.Len(t, users, 20)
	assert.Equal(t, 42, users[0].Id)
	assert.Equal(t, "x", users[0].Username)
	assert.Equal(t, []int{42, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}, collectUserIDs(users))
}

func TestSearchUsersPrioritizesExactIDBeforePagination(t *testing.T) {
	truncateTables(t)
	insertUsersForPaginationTest(t, 42)

	for id := 1; id <= 25; id++ {
		require.NoError(t, DB.Model(&User{}).Where("id = ?", id).Update("display_name", fmt.Sprintf("Match 42 %02d", id)).Error)
	}

	users, total, err := SearchUsers("42", "", nil, nil, 0, 20, NewUserSortOptions("id", "asc"))
	require.NoError(t, err)
	assert.Equal(t, int64(26), total)
	require.Len(t, users, 20)
	assert.Equal(t, 42, users[0].Id)
}
