package service

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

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
