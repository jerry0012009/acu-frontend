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
		ConsoleIDMigrationResult
		OldUserID string `json:"old_user_id"`
		NewUserID string `json:"new_user_id"`
	}
	switch response.StatusCode {
	case http.StatusNotFound:
		return ConsoleIDMigrationResult{Phase: "missing"}, nil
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
	return payload.ConsoleIDMigrationResult, nil
}

func RunConsoleUserIDMigration(ctx context.Context, oldID, newID, actorID int, execute bool) (result ConsoleIDMigrationResult, err error) {
	maintenance := model.ConsoleIDMaintenanceMode()
	defer func() { result.Maintenance = maintenance }()
	operation, err := model.ConsoleUserIDMigrationState(ctx, oldID, newID)
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return result, err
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
		result, err = requestConsoleIDRouterPhase(ctx, "preflight", operation)
		if err != nil || result.Phase != "eligible" || !execute || !maintenance {
			return result, err
		}
		blocker, err = model.ReserveConsoleUserIDMigration(ctx, &operation)
		if err != nil {
			return result, err
		}
		if blocker != "" {
			return ConsoleIDMigrationResult{Phase: "blocked", Blockers: []string{blocker}}, nil
		}
	}
	result = ConsoleIDMigrationResult{OperationID: operation.OperationID, Phase: operation.Phase}
	if !execute || !maintenance || operation.Phase == model.ConsoleIDReleased {
		return result, nil
	}
	switch operation.Phase {
	case model.ConsoleIDReserved:
		routerPhase, err := requestConsoleIDRouterPhase(ctx, "prepare", operation)
		if err != nil {
			return result, err
		}
		if routerPhase.Phase == "blocked" {
			remoteState, err := requestConsoleIDRouterPhase(ctx, "status", operation)
			if err != nil {
				return result, err
			}
			if remoteState.Phase == "missing" {
				if err := operation.DiscardUnprepared(ctx); err != nil {
					return result, err
				}
			}
			return routerPhase, nil
		}
		routerPhase, err = requestConsoleIDRouterPhase(ctx, "status", operation)
		if err != nil || (routerPhase.Phase != "ready" && routerPhase.Phase != "applied") {
			return routerPhase, err
		}
		routerPhase, err = requestConsoleIDRouterPhase(ctx, "apply", operation)
		if err != nil || routerPhase.Phase != "applied" {
			return routerPhase, err
		}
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
