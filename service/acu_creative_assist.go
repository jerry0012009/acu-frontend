package service

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

type CreativeAssistRequest struct {
	Prompt  string `json:"prompt"`
	Mode    string `json:"mode"`
	Context string `json:"context,omitempty"`
}

type CreativeAssistResult struct {
	Status       string                `json:"status"`
	Prompt       string                `json:"prompt"`
	Supplement   string                `json:"supplement"`
	Fingerprint  string                `json:"fingerprint"`
	Presentation *CreativePresentation `json:"presentation,omitempty"`
	References   []struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Quote       string `json:"quote"`
		Scope       string `json:"scope,omitempty"`
		Application string `json:"application,omitempty"`
	} `json:"references"`
}

type CreativePresentation struct {
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Basis   string `json:"basis"`
}

func AssistCreativeRequest(ctx context.Context, userID, tokenID int, requestID string, input CreativeAssistRequest) (CreativeAssistResult, error) {
	if userID <= 0 || len(input.Prompt) == 0 || len(input.Prompt) > 96000 || len(input.Context) > 180000 || (input.Mode != "generate" && input.Mode != "review") {
		return CreativeAssistResult{}, fmt.Errorf("invalid creative request")
	}
	// Scope is determined here from the authenticated account, never client input.
	account, err := model.GetUserCache(userID)
	if err != nil {
		return CreativeAssistResult{}, err
	}
	if account.Quota <= 0 {
		return CreativeAssistResult{}, fmt.Errorf("insufficient balance for creative assistance")
	}
	allowed := false
	filmSpaceID := ""
	timeout := 47 * time.Second
	tapNowReview := false
	if strings.HasPrefix(input.Context, "[ACU TapNow v1]\n") {
		team, err := ResolveTapNowTeam(ctx, userID, tokenID)
		if err != nil || team == nil {
			return CreativeAssistResult{}, fmt.Errorf("TapNow unavailable")
		}
		allowed, filmSpaceID = true, team.SpaceID
		tapNowReview = input.Mode == "review"
		if tapNowReview {
			// Allow the Router's 180s recall budget within the plugin's 190s deadline.
			timeout = 185 * time.Second
		}
	} else {
		access, err := GetPrivateACUPOCAccess()
		if err != nil {
			return CreativeAssistResult{}, err
		}
		for _, space := range access.Spaces {
			if space.Enabled && space.Key == "GYZ" && containsUserID(space.MemberUserIDs, userID) {
				allowed = true
				filmSpaceID = space.SpaceID
			}
		}
	}
	body, err := common.Marshal(map[string]any{
		"userId": strconv.Itoa(userID), "tokenId": strconv.Itoa(tokenID), "requestId": requestID,
		"prompt": input.Prompt, "context": input.Context, "mode": input.Mode, "filmAllowed": allowed, "filmSpaceId": filmSpaceID,
	})
	if err != nil {
		return CreativeAssistResult{}, err
	}
	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	response, err := acuRouterAdminRequestWithTimeout(bounded, timeout, http.MethodPost, "/internal/admin/private-acu/creative-assist", body)
	if err != nil {
		return CreativeAssistResult{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return CreativeAssistResult{}, fmt.Errorf("creative assist HTTP %d", response.StatusCode)
	}
	var result CreativeAssistResult
	if err = common.DecodeJson(response.Body, &result); err != nil {
		return result, err
	}
	if result.Status != "disabled" && result.Status != "no_match" && result.Status != "ready" {
		return result, fmt.Errorf("invalid creative status")
	}
	if result.Prompt == "" || len(result.Prompt) > 110000 {
		return result, fmt.Errorf("invalid effective prompt")
	}
	if !tapNowReview {
		// Keep the original three-field reference contract outside team reviews.
		for i := range result.References {
			result.References[i].Scope, result.References[i].Application = "", ""
		}
		return result, nil
	}

	// Older Routers may compose all generated text from both catalogs. Only
	// the source quotes are independently attributable in a mixed response.
	refs := result.References[:0]
	for _, ref := range result.References {
		if result.Status == "ready" && ref.Scope == "team" && strings.TrimSpace(ref.ID) != "" && strings.TrimSpace(ref.Quote) != "" {
			refs = append(refs, ref)
		}
	}
	if len(refs) == 0 || len(refs) != len(result.References) {
		for i := range refs {
			refs[i].Application = ""
		}
		status := result.Status
		if status == "ready" && len(refs) == 0 {
			status = "no_match"
		}
		return CreativeAssistResult{Status: status, Prompt: input.Prompt, References: refs}, nil
	}
	return result, nil
}
