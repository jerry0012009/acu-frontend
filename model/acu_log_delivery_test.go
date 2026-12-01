package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProjectACULogDeliveryUsesEvidenceNotHTTP499(t *testing.T) {
	for _, tc := range []struct{ name, source, status string }{
		{"historical WorkBuddy", `{"acu_logical_request_id":"req_test","acu_cost_breakdown":{"end_to_end_latency_ms":42790},"admin_info":{"acu_cost_breakdown":{"decision_summary":{"recovery_decision_reason":"output_already_visible"},"channel_attempts":[{"error_category":"client_cancelled","model_visible_output_bytes":345849,"first_model_event_latency_ms":4236,"provider":"internal"}]}}}`, "client_cancelled_after_output"},
		{"ambiguous cancellation", `{"acu_logical_request_id":"req_test","acu_cost_breakdown":{},"admin_info":{"acu_cost_breakdown":{"channel_attempts":[{"error_category":"client_cancelled"}]}}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := &Log{Other: `{"status_code":499}`}
			projectACULogDelivery(log, &Log{Other: tc.source})
			other, err := common.StrToMap(log.Other)
			require.NoError(t, err)
			assert.Equal(t, float64(499), other["status_code"])
			projection := other["acu_log_delivery"].(map[string]interface{})
			if tc.status == "" {
				assert.Nil(t, projection["stream_delivery"])
				return
			}
			assert.Equal(t, float64(4236), projection["first_model_event_latency_ms"])
			assert.Equal(t, tc.status, projection["stream_delivery"].(map[string]interface{})["status"])
			assert.NotContains(t, log.Other, "internal")
		})
	}
}
