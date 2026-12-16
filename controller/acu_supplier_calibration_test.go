package controller

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestACUSupplierCalibrationReceipt(t *testing.T) {
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedis })
	setupACUTraceTargetTestDB(t)
	createACUTraceTargetTestUser(t, 1, common.RoleRootUser, "fixture")
	require.NoError(t, model.DB.AutoMigrate(&model.Channel{}, &model.Option{}))
	const wallet = "aa000000-0000-0000-0000-000000000001"
	const path = "/api/log/acu-channel-monitor/supplier-balances"
	var writes atomic.Int32
	var committed atomic.Bool
	var failRead atomic.Bool
	version := time.Now().UTC().Add(-time.Hour).Format("2006-01-02T15:04:05.000Z")
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/supplier-period-costs") {
			assert.Equal(t, http.MethodGet, r.Method)
			fmt.Fprint(w, `[{"channelId":"a","costCny":"1.23"}]`)
			return
		}
		assert.Equal(t, "/internal/admin/execution-profiles/supplier-balances", r.URL.Path)
		if r.Method == http.MethodGet {
			if failRead.Load() {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			calibrated := "null"
			if committed.Load() {
				calibrated = `"` + version + `"`
			}
			fmt.Fprintf(w, `{"wallets":[{"id":%q,"calibratedAt":%s}],"channels":[{"id":"a","walletId":%q}]}`, wallet, calibrated, wallet)
			return
		}
		var data map[string]any
		assert.NoError(t, common.DecodeJson(r.Body, &data))
		if writes.Add(1) == 1 {
			assert.Nil(t, data["previous"])
			committed.Store(true)
			panic(http.ErrAbortHandler)
		}
		assert.Equal(t, version, data["previous"])
		assert.Equal(t, "1.2300000000", data["costCny"])
		fmt.Fprint(w, `{"saved":true}`)
	}))
	defer upstream.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "fixture")
	put := func(expected string) map[string]any {
		ctx, rec := acuTraceTargetTestContext(path, 1, common.RoleRootUser)
		ctx.Request = httptest.NewRequest(http.MethodPut, path, strings.NewReader(fmt.Sprintf(`{"action":"calibrate","id":%q,"balanceCny":"119.60","expectedCalibratedAt":%s}`, wallet, expected)))
		ACUSupplierBalances(ctx)
		var reply map[string]any
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &reply))
		return reply
	}
	lost := put("null")
	assert.Equal(t, false, lost["success"])
	assert.Equal(t, "calibration_unknown", lost["code"])
	assert.NotContains(t, lost["message"], upstream.URL)
	failRead.Store(true)
	assert.Equal(t, "calibration_not_saved", put("null")["code"])
	require.Equal(t, int32(1), writes.Load())
	failRead.Store(false)
	assert.Equal(t, "calibration_changed", put("null")["code"])
	require.Equal(t, int32(1), writes.Load())
	assert.Equal(t, true, put(`"` + version + `"`)["success"])
	assert.Equal(t, int32(2), writes.Load())
}

func TestACUSupplierCalibrationOldPageRequiresReload(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected upstream %s for a versionless calibration", r.Method)
	}))
	defer upstream.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "fixture")
	ctx, rec := acuTraceTargetTestContext("/api/log/acu-channel-monitor/supplier-balances", 1, common.RoleRootUser)
	ctx.Request = httptest.NewRequest(http.MethodPut, ctx.Request.URL.Path, strings.NewReader(`{"action":"calibrate","id":"wallet","balanceCny":"100"}`))
	ACUSupplierBalances(ctx)
	var reply map[string]any
	require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &reply))
	assert.Equal(t, false, reply["success"])
	assert.Equal(t, "calibration_reload", reply["code"])
	assert.Contains(t, reply["message"], "Reload the page")
}

func TestACUSupplierCalibrationReadFailure(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodGet, r.Method)
		assert.Equal(t, "wallet", r.URL.Query().Get("calibrationWallet"))
		w.WriteHeader(http.StatusGatewayTimeout)
	}))
	defer upstream.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "fixture")
	ctx, rec := acuTraceTargetTestContext("/api/log/acu-channel-monitor/supplier-balances", 1, common.RoleRootUser)
	ctx.Request = httptest.NewRequest(http.MethodPut, ctx.Request.URL.Path, strings.NewReader(`{"action":"calibrate","id":"wallet","balanceCny":"100","expectedCalibratedAt":null}`))
	ACUSupplierBalances(ctx)
	assert.Contains(t, rec.Body.String(), `"code":"calibration_not_saved"`)
}

func TestACUSupplierAbsoluteCalibration(t *testing.T) {
	previousRedis := common.RedisEnabled
	common.RedisEnabled = false
	t.Cleanup(func() { common.RedisEnabled = previousRedis })
	setupACUTraceTargetTestDB(t)
	createACUTraceTargetTestUser(t, 1, common.RoleRootUser, "fixture")
	const id = "aa000000-0000-0000-0000-000000000001"
	const version = "2026-12-10T16:19:27.480Z"
	const path = "/api/log/acu-channel-monitor/supplier-balances"
	var calls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPut, r.Method)
		assert.Equal(t, "/internal/admin/execution-profiles/supplier-balances", r.URL.RequestURI())
		var data map[string]any
		assert.NoError(t, common.DecodeJson(r.Body, &data))
		until, _ := data["until"].(string)
		stamp, err := time.Parse(time.RFC3339Nano, until)
		assert.NoError(t, err)
		assert.WithinDuration(t, time.Now(), stamp, 90*time.Second)
		assert.Equal(t, map[string]any{"action": "calibrate-absolute", "id": id, "balanceCny": "119.6000000001", "previous": version, "until": until, "note": "fixture"}, data)
		switch calls.Add(1) {
		case 1:
			panic(http.ErrAbortHandler)
		case 2:
			w.WriteHeader(http.StatusBadRequest)
			fmt.Fprint(w, `{"error":{"message":"Supplier calibration changed or expired; reload and try again"}}`)
		case 3:
			fmt.Fprint(w, `{"saved":false}`)
		default:
			fmt.Fprint(w, `{"saved":true}`)
		}
	}))
	defer upstream.Close()
	t.Setenv("ACU_ROUTER_INTERNAL_URL", upstream.URL)
	t.Setenv("ACU_ADMIN_TRACE_TOKEN", "fixture")
	put := func(body string) map[string]any {
		ctx, rec := acuTraceTargetTestContext(path, 1, common.RoleRootUser)
		ctx.Request = httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		ACUSupplierBalances(ctx)
		var reply map[string]any
		require.NoError(t, common.Unmarshal(rec.Body.Bytes(), &reply))
		return reply
	}
	body := fmt.Sprintf(`{"action":"calibrate","calibrationMode":"absolute","id":%q,"expectedCalibratedAt":%q,"balanceCny":"119.6000000001","note":"fixture","previous":null,"until":"old","costCny":"0","chargeCny":"0"}`, id, version)
	for _, bad := range []string{strings.Replace(body, "119.6000000001", "-1", 1), strings.Replace(body, id, "invalid", 1), strings.Replace(body, "fixture", strings.Repeat("a", 501), 1)} {
		assert.Equal(t, "calibration_not_saved", put(bad)["code"])
	}
	assert.Equal(t, "calibration_reload", put(strings.Replace(body, "expectedCalibratedAt", "missing", 1))["code"])
	assert.Equal(t, "calibration_reload", put(strings.Replace(body, version, "invalid", 1))["code"])
	assert.Equal(t, "calibration_reload", put(`{"action":"calibrate-absolute","previous":null}`)["code"])
	require.Zero(t, calls.Load())
	assert.Equal(t, "calibration_unknown", put(body)["code"])
	assert.Equal(t, "calibration_changed", put(body)["code"])
	assert.Equal(t, "calibration_unknown", put(body)["code"])
	assert.Equal(t, true, put(body)["success"])
	assert.EqualValues(t, 4, calls.Load())
}
