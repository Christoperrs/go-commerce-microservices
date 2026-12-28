package handler

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/crypto/bcrypt"

	"github.com/portfolio/go-commerce-microservices/pkg/auth"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/middleware"
)

const userKeyPrefix = "auth:user:email:"

type storedUser struct {
	ID           string `json:"id"`
	Email        string `json:"email"`
	FullName     string `json:"full_name"`
	Role         string `json:"role"`
	PasswordHash string `json:"password_hash"`
	CreatedAt    string `json:"created_at"`
}

type registerRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required,min=6"`
	FullName string `json:"full_name" binding:"required"`
	Role     string `json:"role"`
}

type loginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type authResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresAt   string `json:"expires_at"`
	User        struct {
		ID       string `json:"id"`
		Email    string `json:"email"`
		FullName string `json:"full_name"`
		Role     string `json:"role"`
	} `json:"user"`
}

// AuthHandler provides JWT registration, login, and profile endpoints backed by Redis.
type AuthHandler struct {
	redis  *redis.Client
	jwtMgr *auth.JWTManager
}

func NewAuthHandler(redisClient *redis.Client, jwtMgr *auth.JWTManager) *AuthHandler {
	return &AuthHandler{redis: redisClient, jwtMgr: jwtMgr}
}

func (h *AuthHandler) Register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	role := strings.ToUpper(strings.TrimSpace(req.Role))
	if role == "" {
		role = auth.RoleCustomer
	}
	if role != auth.RoleCustomer && role != auth.RoleAdmin {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     "role must be CUSTOMER or ADMIN",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, domain.APIResponse{
			Success:   false,
			Error:     "failed to hash password",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	user := storedUser{
		ID:           uuid.NewString(),
		Email:        email,
		FullName:     strings.TrimSpace(req.FullName),
		Role:         role,
		PasswordHash: string(hash),
		CreatedAt:    time.Now().UTC().Format(time.RFC3339),
	}
	payload, _ := json.Marshal(user)

	created, err := h.redis.SetNX(c.Request.Context(), userKeyPrefix+email, payload, 0).Result()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, domain.APIResponse{
			Success:   false,
			Error:     "auth store unavailable",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}
	if !created {
		c.JSON(http.StatusConflict, domain.APIResponse{
			Success:   false,
			Error:     "email already registered",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	token, exp, err := h.jwtMgr.GenerateToken(user.ID, user.Email, user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, domain.APIResponse{
			Success:   false,
			Error:     "failed to generate token",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	var resp authResponse
	resp.AccessToken = token
	resp.TokenType = "Bearer"
	resp.ExpiresAt = exp.Format(time.RFC3339)
	resp.User.ID = user.ID
	resp.User.Email = user.Email
	resp.User.FullName = user.FullName
	resp.User.Role = user.Role

	c.JSON(http.StatusCreated, domain.APIResponse{
		Success:   true,
		Data:      resp,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	email := strings.ToLower(strings.TrimSpace(req.Email))
	raw, err := h.redis.Get(c.Request.Context(), userKeyPrefix+email).Result()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			c.JSON(http.StatusUnauthorized, domain.APIResponse{
				Success:   false,
				Error:     "invalid email or password",
				RequestID: middleware.RequestIDFromGin(c),
			})
			return
		}
		c.JSON(http.StatusServiceUnavailable, domain.APIResponse{
			Success:   false,
			Error:     "auth store unavailable",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	var user storedUser
	if err := json.Unmarshal([]byte(raw), &user); err != nil {
		c.JSON(http.StatusInternalServerError, domain.APIResponse{
			Success:   false,
			Error:     "failed to decode user record",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, domain.APIResponse{
			Success:   false,
			Error:     "invalid email or password",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	token, exp, err := h.jwtMgr.GenerateToken(user.ID, user.Email, user.Role)
	if err != nil {
		c.JSON(http.StatusInternalServerError, domain.APIResponse{
			Success:   false,
			Error:     "failed to generate token",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	var resp authResponse
	resp.AccessToken = token
	resp.TokenType = "Bearer"
	resp.ExpiresAt = exp.Format(time.RFC3339)
	resp.User.ID = user.ID
	resp.User.Email = user.Email
	resp.User.FullName = user.FullName
	resp.User.Role = user.Role

	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      resp,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *AuthHandler) Me(c *gin.Context) {
	user, ok := middleware.AuthUserFromGin(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, domain.APIResponse{
			Success:   false,
			Error:     "authentication required",
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}
	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      user,
		RequestID: middleware.RequestIDFromGin(c),
	})
}
