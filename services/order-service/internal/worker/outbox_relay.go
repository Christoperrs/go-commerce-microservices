package worker

import (
	"context"
	"time"

	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/domain"
)

// OutboxRelay polls unpublished rows from outbox_events and reliably forwards
// them to RabbitMQ, preventing dual-write data loss.
type OutboxRelay struct {
	repo         domain.OrderRepository
	publisher    domain.OutboxPublisher
	pollInterval time.Duration
	batchSize    int
	log          *zap.Logger
}

func NewOutboxRelay(
	repo domain.OrderRepository,
	publisher domain.OutboxPublisher,
	pollInterval time.Duration,
	log *zap.Logger,
) *OutboxRelay {
	if pollInterval <= 0 {
		pollInterval = time.Second
	}
	if log == nil {
		log = zap.NewNop()
	}
	return &OutboxRelay{
		repo:         repo,
		publisher:    publisher,
		pollInterval: pollInterval,
		batchSize:    25,
		log:          log,
	}
}

func (r *OutboxRelay) Start(ctx context.Context) {
	ticker := time.NewTicker(r.pollInterval)
	defer ticker.Stop()

	r.log.Info("outbox relay started", zap.Duration("poll_interval", r.pollInterval))

	for {
		select {
		case <-ctx.Done():
			r.log.Info("outbox relay stopped")
			return
		case <-ticker.C:
			r.flushOnce(ctx)
		}
	}
}

func (r *OutboxRelay) flushOnce(ctx context.Context) {
	events, err := r.repo.FetchUnpublishedOutbox(ctx, r.batchSize)
	if err != nil {
		r.log.Warn("outbox fetch failed", zap.Error(err))
		return
	}

	for _, evt := range events {
		if err := r.publisher.PublishRaw(ctx, evt.RoutingKey, evt.Payload, evt.RequestID); err != nil {
			r.log.Warn("outbox publish failed, will retry",
				zap.String("outbox_id", evt.ID),
				zap.String("routing_key", evt.RoutingKey),
				zap.Error(err),
			)
			_ = r.repo.IncrementOutboxAttempt(ctx, evt.ID)
			continue
		}

		if err := r.repo.MarkOutboxPublished(ctx, evt.ID, time.Now().UTC()); err != nil {
			r.log.Warn("failed to mark outbox event published",
				zap.String("outbox_id", evt.ID),
				zap.Error(err),
			)
		}
	}
}
