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

	orderv1 "github.com/portfolio/go-commerce-microservices/gen/proto/order/v1"
	"github.com/portfolio/go-commerce-microservices/pkg/config"
	"github.com/portfolio/go-commerce-microservices/pkg/logger"
	"github.com/portfolio/go-commerce-microservices/pkg/rabbitmq"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/client"
	grpcdelivery "github.com/portfolio/go-commerce-microservices/services/order-service/internal/delivery/grpc"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/publisher"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/repository"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/usecase"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/worker"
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
	RabbitMQ struct {
		URL string `mapstructure:"url"`
	} `mapstructure:"rabbitmq"`
	Catalog struct {
		GRPCAddr string `mapstructure:"grpc_addr"`
	} `mapstructure:"catalog"`
	Order struct {
		PaymentTTLMinutes int `mapstructure:"payment_ttl_minutes"`
	} `mapstructure:"order"`
	Outbox struct {
		PollIntervalMS int `mapstructure:"poll_interval_ms"`
	} `mapstructure:"outbox"`
	Sweeper struct {
		PollIntervalSeconds int `mapstructure:"poll_interval_seconds"`
	} `mapstructure:"sweeper"`
}

func main() {
	cfgPath := os.Getenv("CONFIG_PATH")
	if cfgPath == "" {
		cfgPath = "services/order-service/config.yaml"
	}

	defaults := map[string]any{
		"service.name":                  "order-service",
		"grpc.port":                     50051,
		"http.health_port":              8081,
		"log.level":                     "info",
		"log.logstash_addr":             "",
		"postgres.dsn":                  "host=localhost user=commerce password=commerce_secret dbname=orders_db port=5432 sslmode=disable TimeZone=UTC",
		"rabbitmq.url":                  "amqp://guest:guest@localhost:5672/",
		"catalog.grpc_addr":             "localhost:50053",
		"order.payment_ttl_minutes":     15,
		"outbox.poll_interval_ms":       1000,
		"sweeper.poll_interval_seconds": 30,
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
		log.Fatal("failed to connect to postgresql", zap.Error(err))
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Fatal("failed to unwrap sql.DB", zap.Error(err))
	}
	defer func() { _ = sqlDB.Close() }()

	orderRepo := repository.NewPostgresOrderRepository(db)
	if err := orderRepo.AutoMigrate(); err != nil {
		log.Fatal("failed to auto-migrate schema", zap.Error(err))
	}

	amqpConn, err := rabbitmq.ConnectWithRetry(ctx, cfg.RabbitMQ.URL, 15, log)
	if err != nil {
		log.Fatal("failed to connect to rabbitmq", zap.Error(err))
	}
	defer func() { _ = amqpConn.Close() }()

	amqpCh, err := amqpConn.Channel()
	if err != nil {
		log.Fatal("failed to open rabbitmq channel", zap.Error(err))
	}
	defer func() { _ = amqpCh.Close() }()

	if err := rabbitmq.SetupTopology(amqpCh); err != nil {
		log.Fatal("failed to setup rabbitmq topology", zap.Error(err))
	}

	catalogClient, err := client.NewCatalogGRPCClient(cfg.Catalog.GRPCAddr)
	if err != nil {
		log.Fatal("failed to create catalog grpc client", zap.Error(err))
	}
	defer func() { _ = catalogClient.Close() }()

	eventPub := publisher.NewRabbitMQPublisher(amqpCh)
	paymentTTL := time.Duration(cfg.Order.PaymentTTLMinutes) * time.Minute
	orderUC := usecase.NewOrderUsecase(orderRepo, catalogClient, paymentTTL, log)
	orderGRPC := grpcdelivery.NewOrderGRPCServer(orderUC)

	// Background workers: Transactional Outbox Relay + Unpaid Order Expiration Sweeper.
	relay := worker.NewOutboxRelay(orderRepo, eventPub, time.Duration(cfg.Outbox.PollIntervalMS)*time.Millisecond, log)
	go relay.Start(ctx)

	sweeper := worker.NewExpirationSweeper(orderRepo, catalogClient, time.Duration(cfg.Sweeper.PollIntervalSeconds)*time.Second, log)
	go sweeper.Start(ctx)

	grpcServer := grpc.NewServer(
		grpc.UnaryInterceptor(grpcdelivery.UnaryLoggingInterceptor(log)),
	)
	orderv1.RegisterOrderServiceServer(grpcServer, orderGRPC)

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(grpcServer, healthSrv)
	reflection.Register(grpcServer)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.GRPC.Port))
	if err != nil {
		log.Fatal("failed to listen for grpc", zap.Int("port", cfg.GRPC.Port), zap.Error(err))
	}

	go func() {
		log.Info("starting order-service grpc server", zap.Int("port", cfg.GRPC.Port))
		if err := grpcServer.Serve(lis); err != nil {
			log.Error("grpc server stopped with error", zap.Error(err))
		}
	}()

	healthMux := http.NewServeMux()
	healthMux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","service":"order-service"}`))
	})
	healthHTTP := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTP.HealthPort),
		Handler:           healthMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Info("starting order-service health server", zap.Int("port", cfg.HTTP.HealthPort))
		if err := healthHTTP.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("health server stopped with error", zap.Error(err))
		}
	}()

	<-ctx.Done()
	log.Info("shutting down order-service gracefully")
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = healthHTTP.Shutdown(shutdownCtx)
	grpcServer.GracefulStop()
	log.Info("order-service stopped cleanly")
}
