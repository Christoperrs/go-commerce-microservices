package middleware_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/portfolio/go-commerce-microservices/pkg/auth"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/middleware"
)

func TestJWTAuthAndRequireRole(t *testing.T) {
	gin.SetMode(gin.TestMode)
	mgr := auth.NewJWTManager("test-secret", time.Minute)

	r := gin.New()
	r.GET("/admin", middleware.JWTAuth(mgr), middleware.RequireRole(auth.RoleAdmin), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	// Missing token -> 401
	w1 := httptest.NewRecorder()
	req1, _ := http.NewRequest(http.MethodGet, "/admin", nil)
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w1.Code)
	}

	// Customer token -> 403
	custTok, _, _ := mgr.GenerateToken("u-1", "cust@example.com", auth.RoleCustomer)
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest(http.MethodGet, "/admin", nil)
	req2.Header.Set("Authorization", "Bearer "+custTok)
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w2.Code)
	}

	// Admin token -> 200
	adminTok, _, _ := mgr.GenerateToken("a-1", "admin@example.com", auth.RoleAdmin)
	w3 := httptest.NewRecorder()
	req3, _ := http.NewRequest(http.MethodGet, "/admin", nil)
	req3.Header.Set("Authorization", "Bearer "+adminTok)
	r.ServeHTTP(w3, req3)
	if w3.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w3.Code)
	}
}

func TestVerifyWebhookHMAC(t *testing.T) {
	gin.SetMode(gin.TestMode)
	secret := "wh-secret"

	r := gin.New()
	r.POST("/webhook", middleware.VerifyWebhookHMAC(secret), func(c *gin.Context) {
		c.Status(http.StatusOK)
	})

	payload := []byte(`{"order_id":"ord-1","amount_minor":50000}`)
	validSig := auth.ComputeHMACSHA256(secret, payload)

	// Valid signature -> 200
	w1 := httptest.NewRecorder()
	req1, _ := http.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
	req1.Header.Set(middleware.WebhookSigHeaderKey, validSig)
	r.ServeHTTP(w1, req1)
	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w1.Code)
	}

	// Wrong signature -> 401
	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest(http.MethodPost, "/webhook", bytes.NewReader(payload))
	req2.Header.Set(middleware.WebhookSigHeaderKey, "sha256=deadbeef")
	r.ServeHTTP(w2, req2)
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", w2.Code)
	}
}
