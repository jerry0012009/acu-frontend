package model

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
)

// Project settlement evidence onto error rows with one bounded indexed lookup.
func ProjectACULogDelivery(ctx context.Context, logs []*Log) {
	ids := make([]string, 0)
	for _, log := range logs {
		if log.Type == LogTypeError && log.IsStream && log.RequestId != "" {
			ids = append(ids, log.RequestId)
		}
	}
	if len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	var settlements []Log
	if err := LOG_DB.WithContext(ctx).Select("request_id, user_id, token_id, other").
		Where("request_id IN ? AND type = ? AND other LIKE ?", ids, LogTypeConsume, "%acu_logical_request_id%").
		Limit(len(ids) * 4).Find(&settlements).Error; err != nil {
		return
	}
	type key struct {
		request     string
		user, token int
	}
	byRequest := make(map[key]*Log, len(settlements))
	for i := range settlements {
		row := &settlements[i]
		byRequest[key{row.RequestId, row.UserId, row.TokenId}] = row
	}
	for _, log := range logs {
		if log.Type != LogTypeError || !log.IsStream {
			continue
		}
		if row := byRequest[key{log.RequestId, log.UserId, log.TokenId}]; row != nil {
			projectACULogDelivery(log, row)
		}
	}
}

func projectACULogDelivery(log, row *Log) {
	source, err := common.StrToMap(row.Other)
	if err != nil {
		return
	}
	public, _ := source["acu_cost_breakdown"].(map[string]interface{})
	if public == nil {
		return
	}
	other, _ := common.StrToMap(log.Other)
	if other == nil {
		other = make(map[string]interface{})
	}
	projection := map[string]interface{}{}
	for _, field := range []string{"stream_delivery", "end_to_end_latency_ms", "first_model_event_latency_ms"} {
		if value, ok := public[field]; ok {
			projection[field] = value
		}
	}
	// Historical reports retain structured attempt evidence. HTTP 499 alone
	// does not establish either the stream phase or user intent.
	if projection["stream_delivery"] == nil {
		admin, _ := source["admin_info"].(map[string]interface{})
		breakdown, _ := admin["acu_cost_breakdown"].(map[string]interface{})
		decision, _ := breakdown["decision_summary"].(map[string]interface{})
		attempts, _ := breakdown["channel_attempts"].([]interface{})
		if len(attempts) > 0 {
			last, _ := attempts[len(attempts)-1].(map[string]interface{})
			bytes, _ := last["model_visible_output_bytes"].(float64)
			if last["error_category"] == "client_cancelled" && bytes > 0 && decision["recovery_decision_reason"] == "output_already_visible" {
				projection["stream_delivery"] = map[string]interface{}{
					"status": "client_cancelled_after_output", "recovery_reason": "output_already_visible",
					"attempt_count": len(attempts),
				}
				if projection["first_model_event_latency_ms"] == nil {
					projection["first_model_event_latency_ms"] = last["first_model_event_latency_ms"]
				}
			}
		}
	}
	other["acu_log_delivery"] = projection
	other["acu_logical_request_id"] = source["acu_logical_request_id"]
	log.Other = common.MapToJsonStr(other)
}
