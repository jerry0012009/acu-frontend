package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
)

func GetACURetailPricingReport(ctx context.Context) (map[string]interface{}, error) {
	response, err := acuRouterAdminRequestWithTimeout(
		ctx,
		35*time.Second,
		http.MethodGet,
		"/internal/admin/channel-monitor?view=pricing&protocol=all",
		nil,
	)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ACU retail pricing report returned HTTP %d", response.StatusCode)
	}
	var result map[string]interface{}
	if err := common.DecodeJson(response.Body, &result); err != nil {
		return nil, err
	}
	return result, nil
}

func GetACUPublishedPricing(ctx context.Context) (*http.Response, error) {
	return acuRouterAdminRequestWithTimeout(ctx, 5*time.Second, http.MethodGet, "/internal/admin/execution-profiles/public-pricing", nil)
}

func GetACURetailPricing(ctx context.Context, days int, view string) (map[string]interface{}, error) {
	path := "/internal/admin/execution-profiles/retail-pricing?days=" + strconv.Itoa(days)
	if view == "paid" || view == "editor" {
		path += "&view=" + view
	}
	return acuExecutionProfileRequestWithTimeout(ctx, 35*time.Second, http.MethodGet, path, nil)
}

func GetACURetailProbeCost(ctx context.Context, days int, modelID string) (map[string]interface{}, error) {
	params := url.Values{"view": {"probe"}, "days": {strconv.Itoa(days)}, "model": {modelID}}
	return acuExecutionProfileRequest(ctx, http.MethodGet, "/internal/admin/execution-profiles/retail-pricing?"+params.Encode(), nil)
}

func PreviewACURetailPricing(ctx context.Context, input map[string]interface{}, actor, view string, days int) (map[string]interface{}, error) {
	input["actor"] = actor
	path := "/internal/admin/execution-profiles/retail-pricing?days=" + strconv.Itoa(days)
	if view == "editor" {
		path += "&view=editor"
	}
	return acuExecutionProfileRequest(ctx, http.MethodPost, path, input)
}
