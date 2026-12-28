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

	auditv1 "github.com/portfolio/go-commerce-microservices/gen/proto/audit/v1"
	"github.com/portfolio/go-commerce-microservices/pkg/config"
	"github.com/portfolio/go-commerce-microservices/pkg/events"
	"github.com/portfolio/go-commerce-microservices/pkg/logger"
	"github.com/portfolio/go-commerce-microservices/pkg/rabbitmq"
	grpcdelivery "github.com/portfolio/go-commerce-microservices/services/notification-service/internal/delivery/grpc"
	"github.com/portfolio/go-commerce-microservices/services/notification-service/internal/repository"
	"github.com/portfolio/go-commerce-microservices/services/notification-service/internal/worker"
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
	MongoDB struct {
		URI      string `mapstructure:"uri"`
		Database string `mapstructure:"database"`
	} `mapstructure:"mongodb"`
	RabbitMQ struct {
		URL string `mapstructure:"url"`
	} `mapstructure:"rabbitmq"`
	Worker struct {
		Count      int `mapstructure:"count"`
		MaxRetries int `mapstructure:"max_retries"`
	} `mapstructure:"worker"`
}

func main() {
	cfgPath := os.Getenv("CONFIG_PATH")
	if cfgPath == "" {
		cfgPath = "services/notification-service/config.yaml"
	}

	defaults := map[string]any{
		"service.name":       "notification-service",
		"grpc.port":          50052,
		"http.health_port":   8082,
		"log.level":          "info",
		"log.logstash_addr":  "",
		"mongodb.uri":        "mongodb://localhost:27017",
		"mongodb.database":   "notifications_db",
		"rabbitmq.url":       "amqp://guest:guest@localhost:5672/",
		"worker.count":       4,
		"worker.max_retries": 3,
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

	mongoClient, err := repository.ConnectMongo(ctx, cfg.MongoDB.URI, log)
	if err != nil {
		log.Fatal("failed to connect to mongodb", zap.Error(err))
	}
	defer func() {
		discCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = mongoClient.Disconnect(discCtx)
	}()

	auditRepo := repository.NewMongoAuditRepository(mongoClient.Database(cfg.MongoDB.Database))
	if err := auditRepo.EnsureIndexes(ctx); err != nil {
		log.Warn("failed to ensure mongodb indexes", zap.Error(err))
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

	prefetch := cfg.Worker.Count * 2
	if prefetch <= 0 {
		prefetch = 8
	}
	if err := amqpCh.Qos(prefetch, 0, false); err != nil {
		log.Fatal("failed to set rabbitmq qos", zap.Error(err))
	}

	deliveries, err := amqpCh.Consume(
		events.NotificationQueue,
		cfg.Service.Name,
		false, // manual ack
		false,
		false,
		false,
		nil,
	)
	if err != nil {
		log.Fatal("failed to start rabbitmq consumer", zap.Error(err))
	}

	processor := worker.NewOrderEventProcessor(auditRepo, log)
	pool := worker.NewPool(worker.PoolConfig{
		WorkerCount: cfg.Worker.Count,
		MaxRetries:  cfg.Worker.MaxRetries,
		QueueSize:   prefetch,
		BaseBackoff: 250 * time.Millisecond,
	}, processor.Handle, log)

	workerCtx, cancelWorkers := context.WithCancel(context.Background())
	pool.Start(workerCtx)

	// Consumer pump goroutine forwarding RabbitMQ messages into the worker pool.
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-deliveries:
				if !ok {
					log.Warn("rabbitmq delivery channel closed")
					return
				}
				d := msg
				job := worker.Job{
					ID:      d.MessageId,
					Payload: d.Body,
					Ack: func() error {
						return d.Ack(false)
					},
					Nack: func(requeue bool) error {
						return d.Nack(false, requeue)
					},
				}
				if err := pool.Submit(ctx, job); err != nil {
					log.Warn("dropping job submission during shutdown", zap.String("job_id", job.ID))
					return
				}
			}
		}
	}()

	grpcServer := grpc.NewServer()
	auditv1.RegisterAuditServiceServer(grpcServer, grpcdelivery.NewAuditGRPCServer(auditRepo))

	healthSrv := health.NewServer()
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_SERVING)
	healthpb.RegisterHealthServer(grpcServer, healthSrv)
	reflection.Register(grpcServer)

	lis, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.GRPC.Port))
	if err != nil {
		log.Fatal("failed to listen for grpc", zap.Int("port", cfg.GRPC.Port), zap.Error(err))
	}

	go func() {
		log.Info("starting notification-service grpc server", zap.Int("port", cfg.GRPC.Port))
		if err := grpcServer.Serve(lis); err != nil {
			log.Error("grpc server stopped with error", zap.Error(err))
		}
	}()

	healthMux := http.NewServeMux()
	healthMux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","service":"notification-service"}`))
	})
	healthHTTP := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.HTTP.HealthPort),
		Handler:           healthMux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		log.Info("starting notification-service health server", zap.Int("port", cfg.HTTP.HealthPort))
		if err := healthHTTP.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("health server stopped with error", zap.Error(err))
		}
	}()

	<-ctx.Done()
	log.Info("shutting down notification-service gracefully")
	healthSrv.SetServingStatus("", healthpb.HealthCheckResponse_NOT_SERVING)

	// 1. Stop accepting new messages from RabbitMQ.
	<-pumpDone
	// 2. Drain in-flight worker pool jobs.
	pool.Shutdown()
	cancelWorkers()
	// 3. Stop gRPC and health HTTP servers.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = healthHTTP.Shutdown(shutdownCtx)
	grpcServer.GracefulStop()
	log.Info("notification-service stopped cleanly")
}
