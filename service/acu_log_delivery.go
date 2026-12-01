package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
)

var deliveryID = regexp.MustCompile(`^req_[A-Za-z0-9_-]{1,128}$`)
var deliveryHost = regexp.MustCompile(`(?i)^[a-z0-9.-]{1,253}(:[0-9]{1,5})?$`)
var deliveryClient = regexp.MustCompile(`(?i)(?:^|[\s(])(WorkBuddy|codex_exec|codex_cli_rs|claude-cli|CLI)/([\w.+-]{1,40})(?:[\s;)]|$)`)

func GetACULogProfileCost(ctx context.Context, profile, days string) (map[string]interface{}, error) {
	if len(profile) == 0 || len(profile) > 255 || (days != "7" && days != "30") {
		return nil, fmt.Errorf("invalid Profile or period")
	}
	q := url.Values{"profile": {profile}, "days": {days}}
	res, err := acuRouterAdminRequestWithTimeout(ctx, 12*time.Second, http.MethodGet, "/internal/admin/execution-profiles/profile-period-cost?"+q.Encode(), nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("Profile cost unavailable")
	}
	var result map[string]interface{}
	err = common.DecodeJson(res.Body, &result)
	return result, err
}

func GetACULogDelivery(ctx context.Context, id string, user int, request string, admin bool) (map[string]interface{}, error) {
	if !deliveryID.MatchString(id) || len(request) > 64 {
		return nil, fmt.Errorf("invalid request")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if admin && request != "" {
		var rows []model.Log
		if err := model.LOG_DB.WithContext(ctx).Select("user_id, other").Where("request_id = ? AND type = ?", request, model.LogTypeConsume).Limit(4).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, row := range rows {
			other, _ := common.StrToMap(row.Other)
			if other["acu_logical_request_id"] == id {
				user = row.UserId
				break
			}
		}
	}
	res, err := acuRouterAdminRequestWithTimeout(ctx, 1500*time.Millisecond, http.MethodGet, fmt.Sprintf("/internal/admin/traces/%s/delivery?owner=%d", id, user), nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("delivery unavailable")
	}
	var data struct {
		Agent     string `json:"agent"`
		Host      string `json:"ingress_host"`
		Completed *bool  `json:"protocol_completed"`
		Bytes     *int64 `json:"router_body_bytes_queued"`
		Age       *int64 `json:"last_body_write_age_ms"`
		At        string `json:"last_body_write_at"`
	}
	if err := common.DecodeJson(res.Body, &data); err != nil {
		return nil, err
	}
	result := map[string]interface{}{}
	if groups := deliveryClient.FindStringSubmatch(data.Agent); groups != nil {
		result["client"] = map[string]string{"name": groups[1], "version": groups[2]}
	}
	if deliveryHost.MatchString(data.Host) {
		result["ingress_host"] = data.Host
	}
	if data.Completed != nil {
		result["protocol_completed"] = data.Completed
	}
	if data.Bytes != nil {
		result["router_body_bytes_queued"] = data.Bytes
	}
	if data.Age != nil {
		result["last_body_write_age_ms"] = data.Age
	}
	if data.At != "" {
		result["last_body_write_at"] = data.At
	}
	return result, nil
}
