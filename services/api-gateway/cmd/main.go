package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/pkg/auth"
	"github.com/portfolio/go-commerce-microservices/pkg/config"
	"github.com/portfolio/go-commerce-microservices/pkg/logger"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/cache"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/client"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/handler"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/middleware"
)

type appConfig struct {
	Service struct {
		Name string `mapstructure:"name"`
	} `mapstructure:"service"`
	HTTP struct {
		Port int `mapstructure:"port"`
	} `mapstructure:"http"`
	Log struct {
		Level        string `mapstructure:"level"`
		LogstashAddr string `mapstructure:"logstash_addr"`
	} `mapstructure:"log"`
	Redis struct {
		Addr            string `mapstructure:"addr"`
		Password        string `mapstructure:"password"`
		DB              int    `mapstructure:"db"`
		CacheTTLSeconds int    `mapstructure:"cache_ttl_seconds"`
	} `mapstructure:"redis"`
	RateLimit struct {
		RequestsPerMinute int64 `mapstructure:"requests_per_minute"`
	} `mapstructure:"ratelimit"`
	Auth struct {
		JWTSecret     string `mapstructure:"jwt_secret"`
		JWTTTLMinutes int    `mapstructure:"jwt_ttl_minutes"`
	} `mapstructure:"auth"`
	Webhook struct {
		HMACSecret string `mapstructure:"hmac_secret"`
	} `mapstructure:"webhook"`
	GRPC struct {
		OrderServiceAddr        string `mapstructure:"order_service_addr"`
		NotificationServiceAddr string `mapstructure:"notification_service_addr"`
		CatalogServiceAddr      string `mapstructure:"catalog_service_addr"`
	} `mapstructure:"grpc"`
}

func main() {
	cfgPath := os.Getenv("CONFIG_PATH")
	if cfgPath == "" {
		cfgPath = "services/api-gateway/config.yaml"
	}

	defaults := map[string]any{
		"service.name":                   "api-gateway",
		"http.port":                      8080,
		"log.level":                      "info",
		"log.logstash_addr":              "",
		"redis.addr":                     "localhost:6379",
		"redis.password":                 "",
		"redis.db":                       0,
		"redis.cache_ttl_seconds":        60,
		"ratelimit.requests_per_minute":  60,
		"auth.jwt_secret":                "dev-jwt-secret-change-me",
		"auth.jwt_ttl_minutes":           60,
		"webhook.hmac_secret":            "dev-webhook-secret-change-me",
		"grpc.order_service_addr":        "localhost:50051",
		"grpc.notification_service_addr": "localhost:50052",
		"grpc.catalog_service_addr":      "localhost:50053",
	}

	cfg, err := config.Load[appConfig](cfgPath, defaults)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to load config: %v\n", err)
		os.Exit(1)
	}

	log, cleanupLog, err := logger.New(cfg.Service.Name, cfg.Log.Level, cfg.Log.LogstashAddr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to init logger: %v\n", err)
		os.Exit(1)
	}
	defer cleanupLog()

	redisClient := redis.NewClient(&redis.Options{
		Addr:     cfg.Redis.Addr,
		Password: cfg.Redis.Password,
		DB:       cfg.Redis.DB,
	})
	defer func() { _ = redisClient.Close() }()

	orderCache := cache.NewRedisOrderCache(redisClient, time.Duration(cfg.Redis.CacheTTLSeconds)*time.Second)

	orderClient, err := client.NewOrderGRPCClient(cfg.GRPC.OrderServiceAddr)
	if err != nil {
		log.Fatal("failed to create order grpc client", zap.Error(err))
	}
	defer func() { _ = orderClient.Close() }()

	auditClient, err := client.NewAuditGRPCClient(cfg.GRPC.NotificationServiceAddr)
	if err != nil {
		log.Fatal("failed to create audit grpc client", zap.Error(err))
	}
	defer func() { _ = auditClient.Close() }()

	catalogClient, err := client.NewCatalogGRPCClient(cfg.GRPC.CatalogServiceAddr)
	if err != nil {
		log.Fatal("failed to create catalog grpc client", zap.Error(err))
	}
	defer func() { _ = catalogClient.Close() }()

	jwtMgr := auth.NewJWTManager(cfg.Auth.JWTSecret, time.Duration(cfg.Auth.JWTTTLMinutes)*time.Minute)
	authHandler := handler.NewAuthHandler(redisClient, jwtMgr)
	catalogHandler := handler.NewCatalogHandler(catalogClient, log)
	orderHandler := handler.NewOrderHandler(orderClient, auditClient, orderCache, log)

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())
	router.Use(middleware.SecurityHeaders())
	router.Use(middleware.RequestID())
	router.Use(middleware.ZapLogger(log))

	router.GET("/health", func(c *gin.Context) {
		redisStatus := "ok"
		if err := orderCache.Ping(c.Request.Context()); err != nil {
			redisStatus = "degraded"
		}
		c.JSON(http.StatusOK, gin.H{
			"status":  "ok",
			"service": cfg.Service.Name,
			"redis":   redisStatus,
		})
	})

	apiV1 := router.Group("/api/v1")
	apiV1.Use(middleware.RateLimiter(redisClient, cfg.RateLimit.RequestsPerMinute, time.Minute, log))

	// Public endpoints
	apiV1.POST("/auth/register", authHandler.Register)
	apiV1.POST("/auth/login", authHandler.Login)
	apiV1.GET("/products", catalogHandler.ListProducts)
	apiV1.GET("/products/:id", catalogHandler.GetProduct)

	// Payment webhook endpoint protected by HMAC-SHA256 signature verification
	apiV1.POST("/orders/:id/payments", middleware.VerifyWebhookHMAC(cfg.Webhook.HMACSecret), orderHandler.ProcessPayment)

	// Authenticated endpoints (CUSTOMER or ADMIN, with anti-IDOR ownership checks)
	authed := apiV1.Group("")
	authed.Use(middleware.JWTAuth(jwtMgr))
	{
		authed.GET("/auth/me", authHandler.Me)
		authed.POST("/orders", orderHandler.CreateOrder)
		authed.GET("/orders", orderHandler.ListOrders)
		authed.GET("/orders/:id", orderHandler.GetOrder)
		authed.GET("/orders/:id/audit", orderHandler.GetOrderAudit)
		authed.GET("/orders/:id/summary", orderHandler.GetOrderSummary)
	}

	// Admin-only endpoints (RBAC)
	admin := apiV1.Group("")
	admin.Use(middleware.JWTAuth(jwtMgr), middleware.RequireRole(auth.RoleAdmin))
	{
		admin.POST("/categories", catalogHandler.CreateCategory)
		admin.POST("/products", catalogHandler.CreateProduct)
		admin.POST("/inventory/:variant_id/restock", catalogHandler.RestockVariant)
		admin.POST("/vouchers", orderHandler.CreateVoucher)
		admin.PATCH("/orders/:id/status", orderHandler.UpdateOrderStatus)
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTP.Port),
		Handler:           router,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	go func() {
		log.Info("starting api-gateway http server", zap.Int("port", cfg.HTTP.Port))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatal("http server stopped with error", zap.Error(err))
		}
	}()

	<-ctx.Done()
	log.Info("shutting down api-gateway gracefully")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("api-gateway graceful shutdown error", zap.Error(err))
	}
	log.Info("api-gateway stopped cleanly")
}
