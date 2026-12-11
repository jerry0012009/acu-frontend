package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConsoleUserIDDoesNotApplyRouterBeforeConsoleSettlement(t *testing.T) {
	ctx := context.Background()
	user := setupAuthSessionTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ConsoleUserIDMigration{}, &model.Task{}, &model.Midjourney{}, &model.ACUUsageFinalize{}, &model.TopUp{}, &model.SubscriptionOrder{}))
	operation := model.ConsoleUserIDMigration{OperationID: "00596bfd-15ef-4b50-aa0f-e9503a052529", OldUserID: user.Id, NewUserID: 50, ActorID: 1, Phase: model.ConsoleIDReserved}
	require.NoError(t, model.DB.Create(&operation).Error)
	require.NoError(t, model.DB.Create(&model.ACUUsageFinalize{UserId: user.Id, Status: "unsettled"}).Error)
	requests := make(chan string, 4)
	router := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests <- request.URL.Path
		_, _ = response.Write([]byte(`{"operation_id":"00596bfd-15ef-4b50-aa0f-e9503a052529","old_user_id":"1","new_user_id":"50","phase":"ready"}`))
	}))
	t.Cleanup(router.Close)
	t.Setenv("CONSOLE_USER_ID_MAINTENANCE", "false")
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_TRUSTED_IDENTITY_SECRET", "synthetic-router-secret")

	status, err := RunConsoleUserIDMigration(ctx, user.Id, 50, 1, true, operation.OperationID, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"pending_console_work"}, status.Blockers)
	assert.True(t, status.CanAbort)
	require.Len(t, requests, 2)
	assert.Equal(t, "/internal/admin/user-id-migrations/prepare", <-requests)
	assert.Equal(t, "/internal/admin/user-id-migrations/status", <-requests)
}

func TestConsoleUserIDRejectsConfirmationForCanceledPlan(t *testing.T) {
	ctx := context.Background()
	t.Setenv("CONSOLE_USER_ID_MAINTENANCE", "false")
	user := setupAuthSessionTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ConsoleUserIDMigration{}))
	operation := model.ConsoleUserIDMigration{OperationID: "00596bfd-15ef-4b50-aa0f-e9503a052529", OldUserID: user.Id, NewUserID: 50, ActorID: 1}
	created, err := model.PlanConsoleUserIDMigration(ctx, &operation)
	require.NoError(t, err)
	require.True(t, created)
	for attempt := 0; attempt < 2; attempt++ {
		result, err := RunConsoleUserIDMigration(ctx, user.Id, 50, 1, false, "", operation.OperationID)
		require.NoError(t, err)
		assert.Equal(t, model.ConsoleIDAborted, result.Phase)
	}
	replacement := model.ConsoleUserIDMigration{OperationID: "fcb3d268-c184-47da-8914-164708a8c0b0", OldUserID: user.Id, NewUserID: 50, ActorID: 1}
	created, err = model.PlanConsoleUserIDMigration(ctx, &replacement)
	require.NoError(t, err)
	require.True(t, created)
	_, err = RunConsoleUserIDMigration(ctx, user.Id, 50, 1, true, operation.OperationID, "")
	require.ErrorIs(t, err, model.ErrConsoleMigrationConflict)
	current, err := model.ConsoleUserIDMigrationByOperation(ctx, replacement.OperationID, user.Id, 50)
	require.NoError(t, err)
	assert.Equal(t, replacement.OperationID, current.OperationID)
	assert.Equal(t, model.ConsoleIDPlanned, current.Phase)
}

func TestConsoleUserIDPlannedAbortDoesNotRequireMaintenanceMode(t *testing.T) {
	ctx := context.Background()
	t.Setenv("CONSOLE_USER_ID_MAINTENANCE", "false")
	user := setupAuthSessionTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ConsoleUserIDMigration{}))
	operation := model.ConsoleUserIDMigration{OperationID: "00596bfd-15ef-4b50-aa0f-e9503a052529", OldUserID: user.Id, NewUserID: 50, ActorID: 1}
	created, err := model.PlanConsoleUserIDMigration(ctx, &operation)
	require.NoError(t, err)
	require.True(t, created)
	status, err := RunConsoleUserIDMigration(ctx, user.Id, 50, 1, false, "", operation.OperationID)
	require.NoError(t, err)
	assert.Equal(t, model.ConsoleIDAborted, status.Phase)
	current, err := model.ConsoleUserIDMigrationByOperation(ctx, operation.OperationID, user.Id, 50)
	require.NoError(t, err)
	assert.Equal(t, model.ConsoleIDAborted, current.Phase)
}

func TestConsoleUserIDAbortRequiresRouterConfirmation(t *testing.T) {
	ctx := context.Background()
	user := setupAuthSessionTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ConsoleUserIDMigration{}))
	operation := model.ConsoleUserIDMigration{
		OperationID: "00596bfd-15ef-4b50-aa0f-e9503a052529", OldUserID: user.Id, NewUserID: 50,
		ActorID: 1, Phase: model.ConsoleIDReserved,
	}
	require.NoError(t, model.DB.Create(&operation).Error)
	responses := make(chan string, 3)
	responses <- ""
	responses <- `{"operation_id":"00596bfd-15ef-4b50-aa0f-e9503a052529","old_user_id":"1","new_user_id":"51","phase":"aborted"}`
	responses <- `{"operation_id":"00596bfd-15ef-4b50-aa0f-e9503a052529","old_user_id":"1","new_user_id":"50","phase":"aborted"}`
	calls := make(chan string, 3)
	router := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		calls <- request.URL.Path
		if body := <-responses; body != "" {
			_, _ = response.Write([]byte(body))
			return
		}
		response.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(router.Close)
	t.Setenv("CONSOLE_USER_ID_MAINTENANCE", "false")
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_TRUSTED_IDENTITY_SECRET", "synthetic-router-secret")

	_, err := RunConsoleUserIDMigration(ctx, user.Id, 50, 1, false, "", operation.OperationID)
	require.ErrorContains(t, err, "HTTP 503")
	status, err := RunConsoleUserIDMigration(ctx, user.Id, 50, 1, false, "", "")
	require.NoError(t, err)
	assert.True(t, status.CanAbort)
	assert.Equal(t, model.ConsoleIDAbortPending, status.Phase)
	_, err = RunConsoleUserIDMigration(ctx, user.Id, 50, 1, true, operation.OperationID, "")
	require.ErrorContains(t, err, "unexpected Router migration identity")
	status, err = RunConsoleUserIDMigration(ctx, user.Id, 50, 1, false, "", operation.OperationID)
	require.NoError(t, err)
	assert.Equal(t, model.ConsoleIDAborted, status.Phase)
	assert.False(t, status.CanAbort)
	assert.Len(t, calls, 3)
	for len(calls) > 0 {
		assert.Equal(t, "/internal/admin/user-id-migrations/abort", <-calls)
	}

	successor := operation
	successor.OperationID = "30596bfd-15ef-4b50-aa0f-e9503a052529"
	require.NoError(t, model.DB.Create(&successor).Error)
	status, err = RunConsoleUserIDMigration(ctx, user.Id, 50, 1, false, "", operation.OperationID)
	require.NoError(t, err)
	assert.Equal(t, model.ConsoleIDAborted, status.Phase)
	state, err := model.ConsoleUserIDMigrationState(ctx, user.Id, 50)
	require.NoError(t, err)
	assert.Equal(t, successor.OperationID, state.OperationID)
	assert.Equal(t, model.ConsoleIDReserved, state.Phase)
}

func TestConsoleUserIDAbortAfterRouterApplyKeepsOperationFenced(t *testing.T) {
	ctx := context.Background()
	user := setupAuthSessionTestDB(t)
	require.NoError(t, model.DB.AutoMigrate(&model.ConsoleUserIDMigration{}))
	operation := model.ConsoleUserIDMigration{
		OperationID: "00596bfd-15ef-4b50-aa0f-e9503a052529", OldUserID: user.Id, NewUserID: 50,
		ActorID: 1, Phase: model.ConsoleIDReserved,
	}
	require.NoError(t, model.DB.Create(&operation).Error)
	router := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		assert.Equal(t, "/internal/admin/user-id-migrations/abort", request.URL.Path)
		_, _ = response.Write([]byte(`{"operation_id":"00596bfd-15ef-4b50-aa0f-e9503a052529","old_user_id":"1","new_user_id":"50","phase":"applied"}`))
	}))
	t.Cleanup(router.Close)
	t.Setenv("CONSOLE_USER_ID_MAINTENANCE", "true")
	t.Setenv("ACU_ROUTER_INTERNAL_URL", router.URL)
	t.Setenv("ACU_TRUSTED_IDENTITY_SECRET", "synthetic-router-secret")

	status, err := RunConsoleUserIDMigration(ctx, user.Id, 50, 1, false, "", operation.OperationID)
	require.NoError(t, err)
	assert.Equal(t, model.ConsoleIDRouterApplied, status.Phase)
	assert.False(t, status.CanAbort)
	state, err := model.ConsoleUserIDMigrationState(ctx, user.Id, 50)
	require.NoError(t, err)
	assert.Equal(t, operation.OperationID, state.OperationID)
	assert.Equal(t, model.ConsoleIDRouterApplied, state.Phase)
	require.NoError(t, model.DB.First(&model.User{}, user.Id).Error)
}
