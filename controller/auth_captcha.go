package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const registrationCaptchaCookie = "acu_registration_captcha"

func GetAuthCaptcha(c *gin.Context) {
	purpose := c.Query("purpose")
	switch purpose {
	case "login", "register", "register-email", "reset-email":
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "Invalid verification purpose"})
		return
	}
	client := service.AuthCaptchaClient{IP: c.ClientIP()}
	if purpose == "register" || purpose == "register-email" {
		client.BrowserID = registrationCaptchaBrowser(c)
		if client.BrowserID == "" {
			client.BrowserID = uuid.NewString()
		}
	}
	challenge, err := service.NewAuthCaptcha(c.Request.Context(), purpose, client)
	if err != nil {
		authProtectionUnavailable(c)
		return
	}
	if client.BrowserID != "" {
		http.SetCookie(c.Writer, &http.Cookie{
			Name:     registrationCaptchaCookie,
			Value:    client.BrowserID,
			Path:     "/api",
			MaxAge:   600,
			HttpOnly: true,
			Secure:   common.SessionCookieSecure,
			SameSite: http.SameSiteStrictMode,
		})
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "data": challenge})
}

func registrationCaptchaBrowser(c *gin.Context) string {
	id, _ := c.Cookie(registrationCaptchaCookie)
	if len(id) != 36 || uuid.Validate(id) != nil {
		return ""
	}
	return id
}

func authProtectionUnavailable(c *gin.Context) {
	c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "code": "AUTH_PROTECTION_UNAVAILABLE", "message_key": "Verification is temporarily unavailable. Please retry.", "message": "Verification is temporarily unavailable. Please retry."})
	c.Abort()
}

func requireAuthCaptcha(c *gin.Context, purpose, id, answer string) bool {
	client := service.AuthCaptchaClient{IP: c.ClientIP(), BrowserID: registrationCaptchaBrowser(c)}
	ok, err := service.VerifyAuthCaptcha(c.Request.Context(), id, answer, purpose, client)
	if err != nil {
		authProtectionUnavailable(c)
		return false
	}
	if !ok {
		c.JSON(http.StatusOK, gin.H{"success": false, "code": "CAPTCHA_REQUIRED", "message_key": "Please enter a new image verification code.", "message": "Please enter a new image verification code."})
		c.Abort()
		return false
	}
	return true
}

func AuthEmailProtection(purpose string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !requireAuthCaptcha(c, purpose, c.Query("captcha_id"), c.Query("captcha_answer")) {
			return
		}
		allowed, err := service.TakeAuthEmailLimit(c.Request.Context(), c.Query("email"), purpose)
		if err != nil {
			authProtectionUnavailable(c)
			return
		}
		if !allowed {
			c.Header("Retry-After", "60")
			c.JSON(http.StatusTooManyRequests, gin.H{"success": false, "message_key": "Too many verification emails. Please try again later.", "message": "Too many verification emails. Please try again later."})
			c.Abort()
			return
		}
		c.Next()
	}
}
