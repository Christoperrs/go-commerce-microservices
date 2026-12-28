package middleware

import (
	"context"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	// RequestIDHeader is the HTTP header carrying correlation IDs.
	RequestIDHeader = "X-Request-ID"
	requestIDGinKey = "request_id"
)

type requestIDCtxKey struct{}

// RequestID extracts or generates a UUID correlation ID for every HTTP request,
// storing it in both Gin context and request.Context().
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		reqID := strings.TrimSpace(c.GetHeader(RequestIDHeader))
		if reqID == "" {
			reqID = uuid.NewString()
		}

		c.Set(requestIDGinKey, reqID)
		c.Header(RequestIDHeader, reqID)

		ctx := context.WithValue(c.Request.Context(), requestIDCtxKey{}, reqID)
		c.Request = c.Request.WithContext(ctx)

		c.Next()
	}
}

// RequestIDFromContext reads the correlation ID from a standard context.Context.
func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// RequestIDFromGin reads the correlation ID from a Gin context.
func RequestIDFromGin(c *gin.Context) string {
	if v, ok := c.Get(requestIDGinKey); ok {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}
