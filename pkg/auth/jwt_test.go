package auth_test

import (
	"errors"
	"testing"
	"time"

	"github.com/portfolio/go-commerce-microservices/pkg/auth"
)

func TestJWTManager_GenerateAndVerify(t *testing.T) {
	mgr := auth.NewJWTManager("super-secret-key", time.Minute)

	tok, exp, err := mgr.GenerateToken("user-1", "alice@example.com", auth.RoleCustomer)
	if err != nil {
		t.Fatalf("generate token: %v", err)
	}
	if !exp.After(time.Now().UTC()) {
		t.Errorf("expected expiry in the future")
	}

	claims, err := mgr.VerifyToken(tok)
	if err != nil {
		t.Fatalf("verify token: %v", err)
	}
	if claims.UserID != "user-1" || claims.Email != "alice@example.com" || claims.Role != auth.RoleCustomer {
		t.Errorf("unexpected claims: %+v", claims)
	}

	wrongMgr := auth.NewJWTManager("wrong-secret", time.Minute)
	if _, err := wrongMgr.VerifyToken(tok); !errors.Is(err, auth.ErrInvalidToken) {
		t.Errorf("expected ErrInvalidToken with wrong secret, got %v", err)
	}
}

func TestHMACSHA256_Verify(t *testing.T) {
	secret := "webhook-secret"
	body := []byte(`{"payment_method":"QRIS","amount_minor":100000}`)
	sig := auth.ComputeHMACSHA256(secret, body)

	if !auth.VerifyHMACSHA256(secret, body, sig) {
		t.Errorf("expected valid signature to pass")
	}
	if auth.VerifyHMACSHA256(secret, []byte(`{"amount_minor":1}`), sig) {
		t.Errorf("expected tampered body to fail verification")
	}
	if auth.VerifyHMACSHA256(secret, body, "") {
		t.Errorf("expected empty signature to fail verification")
	}
}
