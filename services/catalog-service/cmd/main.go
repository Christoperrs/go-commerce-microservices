package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	catalogv1 "github.com/portfolio/go-commerce-microservices/gen/proto/catalog/v1"
	"github.com/portfolio/go-commerce-microservices/pkg/config"
	"github.com/portfolio/go-commerce-microservices/pkg/logger"
	grpcdelivery "github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/delivery/grpc"
	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/repository"
	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/usecase"
)

type appConfig struct {
	Service struct {
		Name string `mapstructure:"name"`
	} `mapstructure:"service"`
	GRPC struct {
		Port int `mapstructure:"port"`
	} `mapstructure:"grpc"`
	HTTP struct {
		HealthPort int `mapstructure:"health_port"`
	} `mapstructure:"http"`
	Log struct {
		Level        string `mapstructure:"level"`
		LogstashAddr string `mapstructure:"logstash_addr"`
	} `mapstructure:"log"`
	Postgres struct {
		DSN string `mapstructure:"dsn"`
	} `mapstructure:"postgres"`
}

func main() {
	cfgPath := os.Getenv("CONFIG_PATH")
	if cfgPath == "" {
		cfgPath = "services/catalog-service/config.yaml"
	}

	defaults := map[string]any{
		"service.name":      "catalog-service",
		"grpc.port":         50053,
		"http.health_port":  8083,
		"log.level":         "info",
		"log.logstash_addr": "",
		"postgres.dsn":      "host=localhost user=commerce password=commerce_secret dbname=catalog_db port=5432 sslmode=disable TimeZone=UTC",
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := repository.ConnectPostgres(ctx, cfg.Postgres.DSN, log)
	if err != nil {
		log.Fatal("failed to connect to catalog postgresql", zap.Error(err))
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatal("failed to unwrap sql.DB", zap.Error(err))
	}
	defer func() { _ = sqlDB.Close() }()

	repo := repository.NewPostgresCatalogRepository(db)
	if err := repo.AutoMigrate(); err != nil {
		log.Fatal("failed to auto-migrate catalog schema", zap.Error(err))
	}

	catalogUC := usecase.NewCatalogUsecase(repo)
	grpcServer := grpc.NewServer()
	catalogv1.RegisterCatalogServiceServer(grpcServer, grpcdelivery.NewCatalogGRPCServer(catalogUC))

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(grpcServer, healthSrv)
	reflection.Register(grpcServer)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.GRPC.Port))
	if err != nil {
		log.Fatal("failed to listen for grpc", zap.Int("port", cfg.GRPC.Port), zap.Error(err))
	}

	go func() {
		log.Info("starting catalog-service grpc server", zap.Int("port", cfg.GRPC.Port))
		if err := grpcServer.Serve(lis); err != nil {
			log.Error("grpc server stopped with error", zap.Error(err))
		}
	}()

	healthMux := http.NewServeMux()
	healthMux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","service":"catalog-service"}`))
	})
	healthHTTP := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTP.HealthPort),
		Handler:           healthMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Info("starting catalog-service health server", zap.Int("port", cfg.HTTP.HealthPort))
		if err := healthHTTP.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("health server stopped with error", zap.Error(err))
		}
	}()

	<-ctx.Done()
	log.Info("shutting down catalog-service gracefully")
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = healthHTTP.Shutdown(shutdownCtx)
	grpcServer.GracefulStop()
	log.Info("catalog-service stopped cleanly")
}
