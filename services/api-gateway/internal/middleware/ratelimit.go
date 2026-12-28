package middleware

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

// RateLimiter applies a fixed-window per-client-IP rate limit backed by Redis.
// It fails open when Redis is unavailable so transient cache outages do not halt API traffic.
func RateLimiter(client *redis.Client, limit int64, window time.Duration, log *zap.Logger) gin.HandlerFunc {
	if limit <= 0 {
		limit = 60
	}
	if window <= 0 {
		window = time.Minute
	}
	if log == nil {
		log = zap.NewNop()
	}

	return func(c *gin.Context) {
		ctx := c.Request.Context()
		bucket := time.Now().UTC().Truncate(window).Unix()
		key := fmt.Sprintf("ratelimit:%s:%d", c.ClientIP(), bucket)

		pipe := client.Pipeline()
		incr := pipe.Incr(ctx, key)
		pipe.ExpireNX(ctx, key, window)
		if _, err := pipe.Exec(ctx); err != nil {
			log.Warn("rate limiter redis error, failing open", zap.Error(err))
			c.Next()
			return
		}

		count := incr.Val()
		remaining := limit - count
		if remaining < 0 {
			remaining = 0
		}

		c.Header("X-RateLimit-Limit", strconv.FormatInt(limit, 10))
		c.Header("X-RateLimit-Remaining", strconv.FormatInt(remaining, 10))

		if count > limit {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{
				"success":    false,
				"error":      "rate limit exceeded, please retry later",
				"request_id": RequestIDFromGin(c),
			})
			return
		}

		c.Next()
	}
}
