package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/pkg/events"
	"github.com/portfolio/go-commerce-microservices/services/notification-service/internal/domain"
)

// Job represents an asynchronous unit of work with explicit acknowledgement callbacks.
type Job struct {
	ID      string
	Payload []byte
	Ack     func() error
	Nack    func(requeue bool) error
}

// HandlerFunc processes a job payload and returns an error if processing failed.
type HandlerFunc func(ctx context.Context, job Job) error

// PoolConfig configures concurrency and retry behavior for Pool.
type PoolConfig struct {
	WorkerCount int
	MaxRetries  int
	QueueSize   int
	BaseBackoff time.Duration
}

// Pool executes jobs concurrently using a bounded pool of goroutines with
// exponential backoff retries and dead-letter NACK support.
type Pool struct {
	cfg     PoolConfig
	handler HandlerFunc
	log     *zap.Logger
	jobs    chan Job
	wg      sync.WaitGroup
	once    sync.Once
}

// NewPool creates a new bounded goroutine worker pool.
func NewPool(cfg PoolConfig, handler HandlerFunc, log *zap.Logger) *Pool {
	if cfg.WorkerCount <= 0 {
		cfg.WorkerCount = 4
	}
	if cfg.MaxRetries <= 0 {
		cfg.MaxRetries = 3
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = cfg.WorkerCount * 4
	}
	if cfg.BaseBackoff <= 0 {
		cfg.BaseBackoff = 200 * time.Millisecond
	}
	if log == nil {
		log = zap.NewNop()
	}

	return &Pool{
		cfg:     cfg,
		handler: handler,
		log:     log,
		jobs:    make(chan Job, cfg.QueueSize),
	}
}

// Start spawns the configured number of worker goroutines.
func (p *Pool) Start(ctx context.Context) {
	for i := 1; i <= p.cfg.WorkerCount; i++ {
		p.wg.Add(1)
		go p.runWorker(ctx, i)
	}
	p.log.Info("worker pool started",
		zap.Int("worker_count", p.cfg.WorkerCount),
		zap.Int("max_retries", p.cfg.MaxRetries),
	)
}

// Submit enqueues a job into the pool, blocking until space is available or ctx is cancelled.
func (p *Pool) Submit(ctx context.Context, job Job) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case p.jobs <- job:
		return nil
	}
}

// Shutdown closes the jobs channel and waits for all worker goroutines to drain in-flight jobs.
func (p *Pool) Shutdown() {
	p.once.Do(func() {
		close(p.jobs)
		p.wg.Wait()
		p.log.Info("worker pool shut down cleanly")
	})
}

func (p *Pool) runWorker(ctx context.Context, workerID int) {
	defer p.wg.Done()

	for job := range p.jobs {
		p.processWithRetry(ctx, workerID, job)
	}
}

func (p *Pool) processWithRetry(ctx context.Context, workerID int, job Job) {
	var lastErr error
	backoff := p.cfg.BaseBackoff

	for attempt := 1; attempt <= p.cfg.MaxRetries; attempt++ {
		if err := p.handler(ctx, job); err == nil {
			if job.Ack != nil {
				if ackErr := job.Ack(); ackErr != nil {
					p.log.Warn("failed to ack job",
						zap.Int("worker_id", workerID),
						zap.String("job_id", job.ID),
						zap.Error(ackErr),
					)
				}
			}
			return
		} else {
			lastErr = err
		}

		p.log.Warn("job processing failed",
			zap.Int("worker_id", workerID),
			zap.String("job_id", job.ID),
			zap.Int("attempt", attempt),
			zap.Int("max_retries", p.cfg.MaxRetries),
			zap.Error(lastErr),
		)

		if attempt < p.cfg.MaxRetries {
			select {
			case <-ctx.Done():
				break
			case <-time.After(backoff):
				backoff *= 2
			}
		}
	}

	p.log.Error("job exhausted retries, routing to DLQ",
		zap.Int("worker_id", workerID),
		zap.String("job_id", job.ID),
		zap.Error(lastErr),
	)
	if job.Nack != nil {
		if nackErr := job.Nack(false); nackErr != nil {
			p.log.Warn("failed to nack job",
				zap.Int("worker_id", workerID),
				zap.String("job_id", job.ID),
				zap.Error(nackErr),
			)
		}
	}
}

// OrderEventProcessor decodes RabbitMQ order events, simulates notification
// dispatch, and persists immutable audit records in MongoDB.
type OrderEventProcessor struct {
	repo domain.AuditRepository
	log  *zap.Logger
}

// NewOrderEventProcessor constructs an OrderEventProcessor.
func NewOrderEventProcessor(repo domain.AuditRepository, log *zap.Logger) *OrderEventProcessor {
	if log == nil {
		log = zap.NewNop()
	}
	return &OrderEventProcessor{repo: repo, log: log}
}

// Handle decodes the OrderEvent JSON payload and inserts an AuditLog document.
func (p *OrderEventProcessor) Handle(ctx context.Context, job Job) error {
	var evt events.OrderEvent
	if err := json.Unmarshal(job.Payload, &evt); err != nil {
		return fmt.Errorf("unmarshal order event: %w", err)
	}

	msg := buildNotificationMessage(evt)
	entry := &domain.AuditLog{
		ID:             uuid.NewString(),
		OrderID:        evt.OrderID,
		CustomerID:     evt.CustomerID,
		CustomerEmail:  evt.CustomerEmail,
		EventType:      evt.EventType,
		Status:         evt.Status,
		Message:        msg,
		RequestID:      evt.RequestID,
		Channel:        "email",
		DeliveryStatus: "SENT",
		CreatedAt:      time.Now().UTC(),
	}

	if err := p.repo.Insert(ctx, entry); err != nil {
		return err
	}

	p.log.Info("notification dispatched and audited",
		zap.String("order_id", evt.OrderID),
		zap.String("event_type", evt.EventType),
		zap.String("status", evt.Status),
		zap.String("customer_email", evt.CustomerEmail),
		zap.String("request_id", evt.RequestID),
	)

	return nil
}

func buildNotificationMessage(evt events.OrderEvent) string {
	ref := evt.OrderNumber
	if ref == "" {
		ref = evt.OrderID
	}
	switch evt.EventType {
	case "ORDER_CREATED":
		return fmt.Sprintf("Order %s created with grand total %d %s (status: %s)", ref, evt.GrandTotalMinor, evt.Currency, evt.Status)
	case "ORDER_PAID":
		return fmt.Sprintf("Payment received for order %s (%d %s). Preparing fulfillment.", ref, evt.GrandTotalMinor, evt.Currency)
	case "ORDER_EXPIRED":
		return fmt.Sprintf("Order %s expired due to unpaid window. Reserved stock released.", ref)
	case "ORDER_LATE_PAYMENT_REFUND":
		return fmt.Sprintf("Late payment detected for closed order %s (%d %s). Auto-refund queued.", ref, evt.GrandTotalMinor, evt.Currency)
	case "ORDER_STATUS_UPDATED":
		return fmt.Sprintf("Order %s status updated to %s", ref, evt.Status)
	default:
		return fmt.Sprintf("Order %s event %s received (status: %s)", ref, evt.EventType, evt.Status)
	}
}
