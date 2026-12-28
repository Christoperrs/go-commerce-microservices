package worker

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/pkg/events"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/domain"
)

// ExpirationSweeper finds unpaid orders past expires_at, releases their reserved
// inventory in catalog-service, and transitions them to EXPIRED with an outbox event.
type ExpirationSweeper struct {
	repo         domain.OrderRepository
	catalog      domain.CatalogClient
	pollInterval time.Duration
	log          *zap.Logger
}

func NewExpirationSweeper(
	repo domain.OrderRepository,
	catalog domain.CatalogClient,
	pollInterval time.Duration,
	log *zap.Logger,
) *ExpirationSweeper {
	if pollInterval <= 0 {
		pollInterval = 30 * time.Second
	}
	if log == nil {
		log = zap.NewNop()
	}
	return &ExpirationSweeper{
		repo:         repo,
		catalog:      catalog,
		pollInterval: pollInterval,
		log:          log,
	}
}

func (s *ExpirationSweeper) Start(ctx context.Context) {
	ticker := time.NewTicker(s.pollInterval)
	defer ticker.Stop()

	s.log.Info("order expiration sweeper started", zap.Duration("poll_interval", s.pollInterval))

	for {
		select {
		case <-ctx.Done():
			s.log.Info("order expiration sweeper stopped")
			return
		case <-ticker.C:
			s.sweepOnce(ctx)
		}
	}
}

func (s *ExpirationSweeper) sweepOnce(ctx context.Context) {
	now := time.Now().UTC()
	expired, err := s.repo.ListExpiredPending(ctx, now, 20)
	if err != nil {
		s.log.Warn("expiration sweeper query failed", zap.Error(err))
		return
	}

	for i := range expired {
		order := &expired[i]
		stockItems := make([]domain.StockItem, 0, len(order.Items))
		for _, it := range order.Items {
			stockItems = append(stockItems, domain.StockItem{
				VariantID: it.VariantID,
				Quantity:  it.Quantity,
			})
		}

		if s.catalog != nil && len(stockItems) > 0 {
			if err := s.catalog.ReleaseStock(ctx, order.ID, stockItems); err != nil {
				s.log.Warn("failed to release stock for expired order",
					zap.String("order_id", order.ID),
					zap.Error(err),
				)
				continue
			}
		}

		evt := events.OrderEvent{
			EventID:         uuid.NewString(),
			EventType:       "ORDER_EXPIRED",
			OrderID:         order.ID,
			OrderNumber:     order.OrderNumber,
			CustomerID:      order.CustomerID,
			CustomerEmail:   order.CustomerEmail,
			Status:          string(domain.StatusExpired),
			GrandTotalMinor: order.GrandTotalMinor,
			Currency:        order.Currency,
			Reason:          "payment window expired",
			OccurredAt:      now,
		}
		payload, _ := json.Marshal(evt)

		outbox := &domain.OutboxEvent{
			ID:            uuid.NewString(),
			AggregateType: "ORDER",
			AggregateID:   order.ID,
			RoutingKey:    events.OrderExpiredRoutingKey,
			Payload:       payload,
			CreatedAt:     now,
		}

		if _, err := s.repo.UpdateStatusWithOutbox(
			ctx,
			order.ID,
			domain.StatusPendingPayment,
			domain.StatusExpired,
			"payment window expired",
			"expiration-sweeper",
			now,
			outbox,
		); err != nil {
			s.log.Warn("failed to mark order expired",
				zap.String("order_id", order.ID),
				zap.Error(err),
			)
			continue
		}

		s.log.Info("expired unpaid order and released stock",
			zap.String("order_id", order.ID),
			zap.String("order_number", order.OrderNumber),
		)
	}
}
