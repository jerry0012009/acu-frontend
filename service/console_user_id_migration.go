package service

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ConsoleIDMigrationResult struct {
	OperationID string   `json:"operation_id,omitempty"`
	Phase       string   `json:"phase"`
	Blockers    []string `json:"blockers,omitempty"`
	Maintenance bool     `json:"maintenance"`
	CanAbort    bool     `json:"can_abort,omitempty"`
	OldUserID   int      `json:"old_user_id,omitempty"`
	NewUserID   int      `json:"new_user_id,omitempty"`
}

var consoleIDRouterClient = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func requestConsoleIDRouterPhase(ctx context.Context, action string, operation model.ConsoleUserIDMigration) (ConsoleIDMigrationResult, error) {
	var result ConsoleIDMigrationResult
	base := strings.TrimRight(os.Getenv("ACU_ROUTER_INTERNAL_URL"), "/")
	secret := os.Getenv("ACU_TRUSTED_IDENTITY_SECRET")
	if base == "" || secret == "" {
		return result, errors.New("Router migration endpoint is unavailable")
	}
	tuple := struct {
		OperationID string `json:"operation_id"`
		OldUserID   string `json:"old_user_id"`
		NewUserID   string `json:"new_user_id"`
	}{operation.OperationID, strconv.Itoa(operation.OldUserID), strconv.Itoa(operation.NewUserID)}
	body, err := common.Marshal(tuple)
	if err != nil {
		return result, err
	}
	path := "/internal/admin/user-id-migrations/" + action
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, bytes.NewReader(body))
	if err != nil {
		return result, err
	}
	timestamp := time.Now().UTC().Format(time.RFC3339)
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	signature := hmac.New(sha256.New, []byte(secret))
	_, _ = fmt.Fprintf(signature, "acu-user-id-migration-v1\nPOST\n%s\n%s\n%s", path, timestamp, digest)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-ACU-Timestamp", timestamp)
	request.Header.Set("X-ACU-Body-SHA256", digest)
	request.Header.Set("X-ACU-Signature", fmt.Sprintf("%x", signature.Sum(nil)))
	response, err := consoleIDRouterClient.Do(request)
	if err != nil {
		return result, err
	}
	defer response.Body.Close()
	var payload struct {
		OperationID string   `json:"operation_id"`
		Phase       string   `json:"phase"`
		Blockers    []string `json:"blockers"`
		OldUserID   string   `json:"old_user_id"`
		NewUserID   string   `json:"new_user_id"`
	}
	switch response.StatusCode {
	case http.StatusNotFound:
		return result, errors.New("Router migration operation or endpoint unavailable")
	case http.StatusOK, http.StatusConflict:
		if err := common.DecodeJson(io.LimitReader(response.Body, 4096), &payload); err != nil {
			return result, err
		}
	default:
		return result, fmt.Errorf("Router migration returned HTTP %d", response.StatusCode)
	}
	if response.StatusCode == http.StatusConflict {
		if len(payload.Blockers) == 0 {
			payload.Blockers = []string{"identity_reserved"}
		}
		return ConsoleIDMigrationResult{Phase: "blocked", Blockers: payload.Blockers}, nil
	}
	if payload.OperationID != tuple.OperationID || payload.OldUserID != tuple.OldUserID || payload.NewUserID != tuple.NewUserID {
		return result, errors.New("unexpected Router migration identity")
	}
	return ConsoleIDMigrationResult{OperationID: payload.OperationID, Phase: payload.Phase, Blockers: payload.Blockers}, nil
}

func FindConsoleUserIDMigration(ctx context.Context) (ConsoleIDMigrationResult, error) {
	operation, err := model.ActiveConsoleUserIDMigration(ctx)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return ConsoleIDMigrationResult{Phase: "idle"}, nil
	}
	if err != nil {
		return ConsoleIDMigrationResult{}, err
	}
	if operation.Phase == model.ConsoleIDPlanned {
		maintenance := model.ConsoleIDMaintenanceMode()
		return ConsoleIDMigrationResult{Phase: operation.Phase, OperationID: operation.OperationID, OldUserID: operation.OldUserID,
			NewUserID: operation.NewUserID, Maintenance: maintenance, CanAbort: true}, nil
	}
	return RunConsoleUserIDMigration(ctx, operation.OldUserID, operation.NewUserID, 0, false, "", "")
}

func RunConsoleUserIDMigration(ctx context.Context, oldID, newID, actorID int, execute bool, expectedOperationID, abortOperationID string) (result ConsoleIDMigrationResult, err error) {
	maintenance := model.ConsoleIDMaintenanceMode()
	if abortOperationID != "" {
		if execute {
			return result, model.ErrConsoleMigrationConflict
		}
		operation, err := model.ConsoleUserIDMigrationByOperation(ctx, abortOperationID, oldID, newID)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return result, model.ErrConsoleMigrationConflict
		}
		if err != nil {
			return result, err
		}
		if !maintenance && operation.Phase == model.ConsoleIDAborted {
			return ConsoleIDMigrationResult{OperationID: operation.OperationID, Phase: model.ConsoleIDAborted}, nil
		}
		if !maintenance && operation.Phase == model.ConsoleIDPlanned {
			if err := operation.CancelPlan(ctx); err != nil {
				return result, err
			}
			return ConsoleIDMigrationResult{OperationID: operation.OperationID, Phase: model.ConsoleIDAborted}, nil
		}
		if !maintenance {
			return result, model.ErrConsoleMigrationConflict
		}
		result, err = abortConsoleUserIDMigration(ctx, &operation)
		result.OperationID = operation.OperationID
		result.Maintenance = true
		result.CanAbort = operation.Phase == model.ConsoleIDAbortPending
		return result, err
	}
	operation, err := model.ConsoleUserIDMigrationState(ctx, oldID, newID)
	defer func() {
		result.Maintenance = maintenance
		if operation.Phase != "" {
			result.OperationID = operation.OperationID
			result.OldUserID, result.NewUserID = operation.OldUserID, operation.NewUserID
			result.CanAbort = operation.Phase == model.ConsoleIDPlanned ||
				(maintenance && result.Phase != model.ConsoleIDRouterApplied && (operation.Phase == model.ConsoleIDReserved || operation.Phase == model.ConsoleIDAbortPending))
		}
	}()
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return result, err
	}
	if execute && (expectedOperationID == "" || operation.OperationID != expectedOperationID) {
		return result, model.ErrConsoleMigrationConflict
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		blocker, err := model.PreflightConsoleUserIDMigration(ctx, oldID, newID)
		if err != nil {
			return result, err
		}
		if blocker != "" {
			return ConsoleIDMigrationResult{Phase: "blocked", Blockers: []string{blocker}}, nil
		}
		operation = model.ConsoleUserIDMigration{OperationID: uuid.NewString(), OldUserID: oldID, NewUserID: newID, ActorID: actorID}
		created, err := model.PlanConsoleUserIDMigration(ctx, &operation)
		if err != nil {
			return result, err
		}
		if !created {
			operation, err = model.ConsoleUserIDMigrationState(ctx, oldID, newID)
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return ConsoleIDMigrationResult{Phase: "blocked", Blockers: []string{"identity_reserved"}}, nil
			}
			if err != nil {
				return result, err
			}
		}
	}
	if operation.Phase == model.ConsoleIDPlanned {
		result, err = requestConsoleIDRouterPhase(ctx, "preflight", operation)
		if err != nil || result.Phase != "eligible" || !execute || !maintenance {
			return result, err
		}
		blocker, err := model.ReserveConsoleUserIDMigration(ctx, &operation)
		if err != nil {
			return result, err
		}
		if blocker != "" {
			return ConsoleIDMigrationResult{Phase: "blocked", Blockers: []string{blocker}}, nil
		}
	}
	result = ConsoleIDMigrationResult{OperationID: operation.OperationID, Phase: operation.Phase}
	if !execute {
		if maintenance && operation.Phase == model.ConsoleIDReserved {
			remote, err := requestConsoleIDRouterPhase(ctx, "status", operation)
			if err == nil {
				switch remote.Phase {
				case "draining", "ready", "blocked":
					return remote, nil
				case "applied", "released":
					result.Phase = model.ConsoleIDRouterApplied
				}
			}
		}
		return result, nil
	}
	if !maintenance || operation.Phase == model.ConsoleIDReleased {
		return result, nil
	}
	switch operation.Phase {
	case model.ConsoleIDAbortPending:
		return abortConsoleUserIDMigration(ctx, &operation)
	case model.ConsoleIDReserved:
		routerPhase, err := requestConsoleIDRouterPhase(ctx, "prepare", operation)
		if err != nil {
			return result, err
		}
		if routerPhase.Phase == "blocked" {
			return routerPhase, nil
		}
		routerPhase, err = requestConsoleIDRouterPhase(ctx, "status", operation)
		if err != nil || (routerPhase.Phase != "ready" && routerPhase.Phase != "applied") {
			return routerPhase, err
		}
		if routerPhase.Phase == "ready" {
			blocker, err := model.ConsoleUserIDSettlementBlocker(ctx, operation.OldUserID)
			if err != nil {
				return result, err
			}
			if blocker != "" {
				return ConsoleIDMigrationResult{Phase: "draining", Blockers: []string{blocker}}, nil
			}
			routerPhase, err = requestConsoleIDRouterPhase(ctx, "apply", operation)
			if err != nil || routerPhase.Phase != "applied" {
				return routerPhase, err
			}
		}
		if err := operation.RecordRouterPhase(ctx, model.ConsoleIDRouterApplied); err != nil {
			return result, err
		}
		fallthrough
	case model.ConsoleIDRouterApplied:
		if _, err := model.RevokeAllUserSessions(operation.OldUserID, "user_id_changed"); err != nil {
			return result, err
		}
		if err := operation.MovePrimary(ctx); err != nil {
			return result, err
		}
		result.Phase = model.ConsoleIDMoved
		fallthrough
	case model.ConsoleIDMoved:
		if err := operation.MoveLogs(ctx); err != nil {
			return result, err
		}
		result.Phase = model.ConsoleIDLogs
		fallthrough
	case model.ConsoleIDLogs:
		routerPhase, err := requestConsoleIDRouterPhase(ctx, "release", operation)
		if err != nil || routerPhase.Phase != "released" {
			return routerPhase, err
		}
		if err := operation.Release(ctx); err != nil {
			return result, err
		}
		result.Phase = model.ConsoleIDReleased
		return result, nil
	default:
		return result, model.ErrConsoleMigrationConflict
	}
}

func abortConsoleUserIDMigration(ctx context.Context, operation *model.ConsoleUserIDMigration) (ConsoleIDMigrationResult, error) {
	if operation.Phase == model.ConsoleIDPlanned || operation.Phase == model.ConsoleIDReserved {
		if err := operation.RecordRouterPhase(ctx, model.ConsoleIDAbortPending); err != nil {
			return ConsoleIDMigrationResult{}, err
		}
	}
	if operation.Phase == model.ConsoleIDAbortPending {
		remote, err := requestConsoleIDRouterPhase(ctx, "abort", *operation)
		if err != nil {
			return ConsoleIDMigrationResult{}, err
		}
		switch remote.Phase {
		case "aborted", "cancelled":
			if err := operation.RecordRouterPhase(ctx, model.ConsoleIDAborted); err != nil {
				return ConsoleIDMigrationResult{}, err
			}
		case "applied", "released":
			if err := operation.RecordRouterPhase(ctx, model.ConsoleIDRouterApplied); err != nil {
				return ConsoleIDMigrationResult{}, err
			}
		default:
			return ConsoleIDMigrationResult{Phase: model.ConsoleIDAbortPending, Blockers: remote.Blockers}, nil
		}
	}
	return ConsoleIDMigrationResult{Phase: operation.Phase}, nil
}
