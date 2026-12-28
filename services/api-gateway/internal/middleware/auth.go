package middleware

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/portfolio/go-commerce-microservices/pkg/auth"
)

const (
	authUserGinKey      = "auth_user"
	WebhookSigHeaderKey = "X-Webhook-Signature"
)

// AuthUser holds the verified caller identity extracted from a JWT.
type AuthUser struct {
	UserID string `json:"user_id"`
	Email  string `json:"email"`
	Role   string `json:"role"`
}

// SetAuthUser stores an authenticated user in Gin context (used by JWTAuth and unit tests).
func SetAuthUser(c *gin.Context, user *AuthUser) {
	c.Set(authUserGinKey, user)
}

// AuthUserFromGin reads the authenticated user from Gin context.
func AuthUserFromGin(c *gin.Context) (*AuthUser, bool) {
	val, exists := c.Get(authUserGinKey)
	if !exists {
		return nil, false
	}
	user, ok := val.(*AuthUser)
	return user, ok && user != nil
}

// JWTAuth validates the Authorization Bearer token and attaches AuthUser to the context.
func JWTAuth(jwtMgr *auth.JWTManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		header := strings.TrimSpace(c.GetHeader("Authorization"))
		if !strings.HasPrefix(strings.ToLower(header), "bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success":    false,
				"error":      "missing or malformed bearer token",
				"request_id": RequestIDFromGin(c),
			})
			return
		}

		tokenStr := strings.TrimSpace(header[7:])
		claims, err := jwtMgr.VerifyToken(tokenStr)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success":    false,
				"error":      "invalid or expired token",
				"request_id": RequestIDFromGin(c),
			})
			return
		}

		SetAuthUser(c, &AuthUser{
			UserID: claims.UserID,
			Email:  claims.Email,
			Role:   claims.Role,
		})
		c.Next()
	}
}

// RequireRole restricts access to callers whose JWT role matches one of allowedRoles.
func RequireRole(allowedRoles ...string) gin.HandlerFunc {
	allowed := make(map[string]bool, len(allowedRoles))
	for _, r := range allowedRoles {
		allowed[strings.ToUpper(r)] = true
	}

	return func(c *gin.Context) {
		user, ok := AuthUserFromGin(c)
		if !ok {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success":    false,
				"error":      "authentication required",
				"request_id": RequestIDFromGin(c),
			})
			return
		}
		if !allowed[strings.ToUpper(user.Role)] {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{
				"success":    false,
				"error":      "insufficient permissions",
				"request_id": RequestIDFromGin(c),
			})
			return
		}
		c.Next()
	}
}

// VerifyWebhookHMAC verifies the raw request body against X-Webhook-Signature
// using constant-time HMAC-SHA256 comparison, then restores the body for binding.
func VerifyWebhookHMAC(secret string) gin.HandlerFunc {
	return func(c *gin.Context) {
		body, err := io.ReadAll(c.Request.Body)
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
				"success":    false,
				"error":      "failed to read request body",
				"request_id": RequestIDFromGin(c),
			})
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewBuffer(body))

		sig := c.GetHeader(WebhookSigHeaderKey)
		if !auth.VerifyHMACSHA256(secret, body, sig) {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{
				"success":    false,
				"error":      "invalid webhook signature",
				"request_id": RequestIDFromGin(c),
			})
			return
		}

		c.Next()
	}
}

// SecurityHeaders adds baseline HTTP security headers and CORS support.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("X-XSS-Protection", "1; mode=block")
		c.Header("Referrer-Policy", "strict-origin-when-cross-origin")

		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Authorization, Content-Type, Idempotency-Key, X-Request-ID, X-Webhook-Signature")

		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}
