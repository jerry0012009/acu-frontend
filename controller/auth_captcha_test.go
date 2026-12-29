package controller

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func TestLocalCaptchaEmailGuardRejectsMissingWrongReplayAndAllowsValid(t *testing.T) {
	oldEnabled, oldRDB := common.RedisEnabled, common.RDB
	server := miniredis.RunT(t)
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { _ = common.RDB.Close(); common.RedisEnabled, common.RDB = oldEnabled, oldRDB })
	gin.SetMode(gin.TestMode)
	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	passed := 0
	router.GET("/mail", AuthEmailProtection("register-email"), func(c *gin.Context) { passed++; c.JSON(200, gin.H{"success": true}) })
	request := func(query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/mail?email=alice@example.com"+query, nil)
		req.RemoteAddr = "192.0.2.20:1234"
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	assert.Contains(t, request("").Body.String(), "CAPTCHA_REQUIRED")
	store := func(id string) {
		require.NoError(t, common.RDB.Set(context.Background(), "auth-protection:v1:captcha:"+id, common.GenerateHMAC(id+"\x00register-email\x00192.0.2.20\x0012345"), 2*time.Minute).Err())
	}
	store("wrong")
	assert.Contains(t, request("&captcha_id=wrong&captcha_answer=54321").Body.String(), "CAPTCHA_REQUIRED")
	assert.Contains(t, request("&captcha_id=wrong&captcha_answer=12345").Body.String(), "CAPTCHA_REQUIRED")
	store("good")
	assert.Contains(t, request("&captcha_id=good&captcha_answer=12345").Body.String(), `"success":true`)
	assert.Contains(t, request("&captcha_id=good&captcha_answer=12345").Body.String(), "CAPTCHA_REQUIRED")
	store("limited")
	assert.Equal(t, 429, request("&captcha_id=limited&captcha_answer=12345").Code)
	assert.Equal(t, 1, passed, "no email handler runs for rejected or replayed challenges")
}

func TestRegistrationEmailCaptchaSurvivesProxyIPChange(t *testing.T) {
	oldEnabled, oldRDB, oldSecure := common.RedisEnabled, common.RDB, common.SessionCookieSecure
	server := miniredis.RunT(t)
	common.RedisEnabled = true
	common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.SessionCookieSecure = true
	t.Cleanup(func() {
		_ = common.RDB.Close()
		common.RedisEnabled, common.RDB, common.SessionCookieSecure = oldEnabled, oldRDB, oldSecure
	})

	router := gin.New()
	require.NoError(t, router.SetTrustedProxies(nil))
	router.GET("/api/auth/captcha", GetAuthCaptcha)
	router.GET("/api/verification", AuthEmailProtection("register-email"), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"success": true})
	})

	issue := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/captcha?purpose=register-email", nil)
	req.RemoteAddr = "192.0.2.40:1234"
	router.ServeHTTP(issue, req)
	require.Equal(t, http.StatusOK, issue.Code)
	var response struct {
		Success bool                `json:"success"`
		Data    service.AuthCaptcha `json:"data"`
	}
	require.NoError(t, common.Unmarshal(issue.Body.Bytes(), &response))
	require.True(t, response.Success)
	require.NotEmpty(t, response.Data.ID)
	cookies := issue.Result().Cookies()
	require.Len(t, cookies, 1)
	assert.True(t, cookies[0].HttpOnly)
	assert.True(t, cookies[0].Secure)
	assert.Empty(t, cookies[0].Domain)

	// Use a known answer in Redis so this test can exercise the HTTP challenge
	// transition between proxy addresses without decoding the picture.
	id := response.Data.ID
	ipDigest := common.GenerateHMAC(id + "\x00register-email\x00192.0.2.40\x0012345")
	browserDigest := common.GenerateHMAC(id + "\x00register-email\x00browser:" + cookies[0].Value + "\x0012345")
	require.NoError(t, common.RDB.Set(context.Background(), "auth-protection:v1:captcha:"+id, ipDigest+":"+browserDigest, 2*time.Minute).Err())

	submit := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/verification?email=alice@example.com&captcha_id="+id+"&captcha_answer=12345", nil)
		req.RemoteAddr = "192.0.2.41:5678"
		req.AddCookie(cookies[0])
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	assert.JSONEq(t, `{"success":true}`, submit().Body.String())
	assert.Contains(t, submit().Body.String(), "CAPTCHA_REQUIRED")
}

func TestLocalCaptchaLoginDefaultAndFailureThreshold(t *testing.T) {
	oldDB, oldRedis, oldPassword := model.DB, common.RedisEnabled, common.PasswordLoginEnabled
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.User{}))
	model.DB = db
	common.RedisEnabled = false
	common.PasswordLoginEnabled = true
	t.Cleanup(func() { model.DB = oldDB; common.RedisEnabled = oldRedis; common.PasswordLoginEnabled = oldPassword })
	gin.SetMode(gin.TestMode)
	request := func(ip string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/api/user/login", strings.NewReader(`{"username":"local-captcha-no-user","password":"wrong-password"}`))
		c.Request.RemoteAddr = ip + ":1234"
		Login(c)
		return rec
	}
	for i := 0; i < 2; i++ {
		assert.NotContains(t, request("192.0.2.31").Body.String(), "CAPTCHA_REQUIRED")
	}
	assert.Contains(t, request("192.0.2.31").Body.String(), "CAPTCHA_REQUIRED")
	assert.Contains(t, request("192.0.2.31").Body.String(), "CAPTCHA_REQUIRED")
	assert.NotContains(t, request("192.0.2.32").Body.String(), "CAPTCHA_REQUIRED")
	required, err := service.LoginCaptchaRequired(context.Background(), "192.0.2.32", "local-captcha-no-user")
	require.NoError(t, err)
	assert.False(t, required)
}

func TestLocalCaptchaRegistrationCannotBypassEmailOrImage(t *testing.T) {
	oldRegister, oldPassword, oldEmail, oldRedis := common.RegisterEnabled, common.PasswordRegisterEnabled, common.EmailVerificationEnabled, common.RedisEnabled
	common.RegisterEnabled = true
	common.PasswordRegisterEnabled = true
	common.RedisEnabled = false
	t.Cleanup(func() {
		common.RegisterEnabled = oldRegister
		common.PasswordRegisterEnabled = oldPassword
		common.EmailVerificationEnabled = oldEmail
		common.RedisEnabled = oldRedis
	})
	for _, emailRequired := range []bool{true, false} {
		common.EmailVerificationEnabled = emailRequired
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest("POST", "/api/user/register", strings.NewReader(`{"username":"captcha-user","password":"valid-password"}`))
		Register(c)
		assert.Contains(t, rec.Body.String(), `"success":false`)
		if !emailRequired {
			assert.Contains(t, rec.Body.String(), "CAPTCHA_REQUIRED")
		}
	}
}
