package repository

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/portfolio/go-commerce-microservices/pkg/events"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/domain"
)

type VoucherModel struct {
	ID               string    `gorm:"primaryKey;type:varchar(36)"`
	Code             string    `gorm:"type:varchar(64);uniqueIndex;not null"`
	DiscountType     string    `gorm:"type:varchar(16);not null"`
	DiscountValue    int64     `gorm:"type:bigint;not null"`
	MinPurchaseMinor int64     `gorm:"type:bigint;not null;default:0"`
	MaxDiscountMinor int64     `gorm:"type:bigint;not null;default:0"`
	Quota            int32     `gorm:"not null"`
	UsedCount        int32     `gorm:"not null;default:0"`
	StartsAt         time.Time `gorm:"not null"`
	ExpiresAt        time.Time `gorm:"not null"`
	CreatedAt        time.Time `gorm:"not null"`
}

func (VoucherModel) TableName() string { return "vouchers" }

type VoucherUsageModel struct {
	ID                   string    `gorm:"primaryKey;type:varchar(36)"`
	VoucherID            string    `gorm:"type:varchar(36);not null;uniqueIndex:idx_voucher_customer"`
	CustomerID           string    `gorm:"type:varchar(100);not null;uniqueIndex:idx_voucher_customer"`
	OrderID              string    `gorm:"type:varchar(36);uniqueIndex;not null"`
	DiscountAppliedMinor int64     `gorm:"type:bigint;not null"`
	UsedAt               time.Time `gorm:"not null"`
}

func (VoucherUsageModel) TableName() string { return "voucher_usages" }

type OrderModel struct {
	ID                      string           `gorm:"primaryKey;type:varchar(36)"`
	OrderNumber             string           `gorm:"type:varchar(40);uniqueIndex;not null"`
	CustomerID              string           `gorm:"type:varchar(100);not null;index"`
	CustomerEmail           string           `gorm:"type:varchar(255);not null"`
	IdempotencyKey          *string          `gorm:"type:varchar(128);uniqueIndex"`
	Status                  string           `gorm:"type:varchar(32);not null;index"`
	SubtotalMinor           int64            `gorm:"type:bigint;not null"`
	DiscountMinor           int64            `gorm:"type:bigint;not null;default:0"`
	ShippingFeeMinor        int64            `gorm:"type:bigint;not null;default:0"`
	TaxMinor                int64            `gorm:"type:bigint;not null;default:0"`
	GrandTotalMinor         int64            `gorm:"type:bigint;not null"`
	Currency                string           `gorm:"type:varchar(8);not null;default:'IDR'"`
	VoucherCode             string           `gorm:"type:varchar(64)"`
	ShippingAddressSnapshot string           `gorm:"type:jsonb;not null;default:'{}'"`
	Items                   []OrderItemModel `gorm:"foreignKey:OrderID;constraint:OnDelete:CASCADE;"`
	ExpiresAt               time.Time        `gorm:"not null;index"`
	CreatedAt               time.Time        `gorm:"not null"`
	UpdatedAt               time.Time        `gorm:"not null"`
}

func (OrderModel) TableName() string { return "orders" }

type OrderItemModel struct {
	ID                  string `gorm:"primaryKey;type:varchar(36)"`
	OrderID             string `gorm:"type:varchar(36);not null;index"`
	VariantID           string `gorm:"type:varchar(36);not null"`
	ProductNameSnapshot string `gorm:"type:varchar(255);not null"`
	SKUSnapshot         string `gorm:"column:sku_snapshot;type:varchar(100);not null"`
	UnitPriceSnapshot   int64  `gorm:"type:bigint;not null"`
	Quantity            int32  `gorm:"not null"`
	SubtotalMinor       int64  `gorm:"type:bigint;not null"`
}

func (OrderItemModel) TableName() string { return "order_items" }

type OrderStatusHistoryModel struct {
	ID         string    `gorm:"primaryKey;type:varchar(36)"`
	OrderID    string    `gorm:"type:varchar(36);not null;index"`
	FromStatus string    `gorm:"type:varchar(32)"`
	ToStatus   string    `gorm:"type:varchar(32);not null"`
	Reason     string    `gorm:"type:text"`
	ChangedBy  string    `gorm:"type:varchar(100);not null;default:'system'"`
	CreatedAt  time.Time `gorm:"not null"`
}

func (OrderStatusHistoryModel) TableName() string { return "order_status_histories" }

type PaymentModel struct {
	ID             string     `gorm:"primaryKey;type:varchar(36)"`
	OrderID        string     `gorm:"type:varchar(36);not null;index"`
	PaymentMethod  string     `gorm:"type:varchar(50);not null"`
	Provider       string     `gorm:"type:varchar(50);not null"`
	ProviderRefID  string     `gorm:"type:varchar(128);uniqueIndex;not null"`
	IdempotencyKey string     `gorm:"type:varchar(128);uniqueIndex;not null"`
	AmountMinor    int64      `gorm:"type:bigint;not null"`
	Status         string     `gorm:"type:varchar(32);not null"`
	PaidAt         *time.Time `gorm:""`
	CreatedAt      time.Time  `gorm:"not null"`
}

func (PaymentModel) TableName() string { return "payments" }

type RefundModel struct {
	ID          string    `gorm:"primaryKey;type:varchar(36)"`
	PaymentID   string    `gorm:"type:varchar(36);not null"`
	OrderID     string    `gorm:"type:varchar(36);not null;index"`
	AmountMinor int64     `gorm:"type:bigint;not null"`
	Reason      string    `gorm:"type:text;not null"`
	Status      string    `gorm:"type:varchar(32);not null"`
	CreatedAt   time.Time `gorm:"not null"`
}

func (RefundModel) TableName() string { return "refunds" }

type OutboxEventModel struct {
	ID            string     `gorm:"primaryKey;type:varchar(36)"`
	AggregateType string     `gorm:"type:varchar(50);not null"`
	AggregateID   string     `gorm:"type:varchar(36);not null"`
	RoutingKey    string     `gorm:"type:varchar(100);not null"`
	Payload       string     `gorm:"type:jsonb;not null"`
	RequestID     string     `gorm:"type:varchar(100)"`
	Attempts      int        `gorm:"not null;default:0"`
	PublishedAt   *time.Time `gorm:"index"`
	CreatedAt     time.Time  `gorm:"not null"`
}

func (OutboxEventModel) TableName() string { return "outbox_events" }

// ConnectPostgres opens a GORM PostgreSQL connection with retry logic and pool tuning.
func ConnectPostgres(ctx context.Context, dsn string, log *zap.Logger) (*gorm.DB, error) {
	var lastErr error
	backoff := time.Second

	for attempt := 1; attempt <= 10; attempt++ {
		db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
			Logger: gormlogger.Default.LogMode(gormlogger.Warn),
		})
		if err == nil {
			sqlDB, dbErr := db.DB()
			if dbErr == nil {
				if pingErr := sqlDB.PingContext(ctx); pingErr == nil {
					sqlDB.SetMaxOpenConns(25)
					sqlDB.SetMaxIdleConns(10)
					sqlDB.SetConnMaxLifetime(30 * time.Minute)
					log.Info("connected to postgresql", zap.Int("attempt", attempt))
					return db, nil
				} else {
					lastErr = pingErr
				}
			} else {
				lastErr = dbErr
			}
		} else {
			lastErr = err
		}

		log.Warn("postgresql connection failed, retrying",
			zap.Int("attempt", attempt),
			zap.Duration("backoff", backoff),
			zap.Error(lastErr),
		)

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("postgres connect cancelled: %w", ctx.Err())
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}

	return nil, fmt.Errorf("connect postgresql after retries: %w", lastErr)
}

type PostgresOrderRepository struct {
	db *gorm.DB
}

func NewPostgresOrderRepository(db *gorm.DB) *PostgresOrderRepository {
	return &PostgresOrderRepository{db: db}
}

func (r *PostgresOrderRepository) AutoMigrate() error {
	return r.db.AutoMigrate(
		&VoucherModel{},
		&OrderModel{},
		&OrderItemModel{},
		&OrderStatusHistoryModel{},
		&VoucherUsageModel{},
		&PaymentModel{},
		&RefundModel{},
		&OutboxEventModel{},
	)
}

func (r *PostgresOrderRepository) GetByIdempotencyKey(ctx context.Context, key string) (*domain.Order, error) {
	if strings.TrimSpace(key) == "" {
		return nil, domain.ErrOrderNotFound
	}
	var model OrderModel
	err := r.db.WithContext(ctx).Preload("Items").First(&model, "idempotency_key = ?", key).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrOrderNotFound
		}
		return nil, fmt.Errorf("get order by idempotency key: %w", err)
	}
	return toDomainOrder(&model), nil
}

// CreateWithOutbox persists order, items, status history, optional atomic voucher usage,
// and outbox event in a single ACID transaction.
func (r *PostgresOrderRepository) CreateWithOutbox(ctx context.Context, order *domain.Order, voucher *domain.Voucher, outbox *domain.OutboxEvent) error {
	model := toOrderModel(order)
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if voucher != nil {
			res := tx.Exec(
				`UPDATE vouchers SET used_count = used_count + 1 WHERE id = ? AND used_count < quota`,
				voucher.ID,
			)
			if res.Error != nil {
				return fmt.Errorf("increment voucher quota: %w", res.Error)
			}
			if res.RowsAffected == 0 {
				return fmt.Errorf("%w: voucher quota exhausted", domain.ErrVoucherInvalid)
			}
		}

		if err := tx.Create(&model).Error; err != nil {
			return fmt.Errorf("insert order: %w", err)
		}

		if voucher != nil {
			usage := VoucherUsageModel{
				ID:                   uuid.NewString(),
				VoucherID:            voucher.ID,
				CustomerID:           order.CustomerID,
				OrderID:              order.ID,
				DiscountAppliedMinor: order.DiscountMinor,
				UsedAt:               order.CreatedAt,
			}
			if err := tx.Create(&usage).Error; err != nil {
				return fmt.Errorf("%w: voucher already used by customer", domain.ErrVoucherInvalid)
			}
		}

		hist := OrderStatusHistoryModel{
			ID:         uuid.NewString(),
			OrderID:    order.ID,
			FromStatus: "",
			ToStatus:   string(order.Status),
			Reason:     "order created",
			ChangedBy:  order.CustomerID,
			CreatedAt:  order.CreatedAt,
		}
		if err := tx.Create(&hist).Error; err != nil {
			return fmt.Errorf("insert status history: %w", err)
		}

		if outbox != nil {
			if err := tx.Create(toOutboxModel(outbox)).Error; err != nil {
				return fmt.Errorf("insert outbox event: %w", err)
			}
		}
		return nil
	})
}

func (r *PostgresOrderRepository) GetByID(ctx context.Context, id string) (*domain.Order, error) {
	var model OrderModel
	err := r.db.WithContext(ctx).Preload("Items").First(&model, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrOrderNotFound
		}
		return nil, fmt.Errorf("get order %s: %w", id, err)
	}
	return toDomainOrder(&model), nil
}

func (r *PostgresOrderRepository) List(ctx context.Context, filter domain.ListFilter) (*domain.ListResult, error) {
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}

	query := r.db.WithContext(ctx).Model(&OrderModel{})
	if filter.CustomerID != "" {
		query = query.Where("customer_id = ?", filter.CustomerID)
	}

	var total int64
	if err := query.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("count orders: %w", err)
	}

	var models []OrderModel
	if err := query.
		Preload("Items").
		Order("created_at DESC").
		Offset(int((page - 1) * pageSize)).
		Limit(int(pageSize)).
		Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}

	orders := make([]domain.Order, 0, len(models))
	for i := range models {
		orders = append(orders, *toDomainOrder(&models[i]))
	}
	return &domain.ListResult{
		Orders:   orders,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (r *PostgresOrderRepository) UpdateStatusWithOutbox(
	ctx context.Context,
	id string,
	from, to domain.OrderStatus,
	reason, changedBy string,
	updatedAt time.Time,
	outbox *domain.OutboxEvent,
) (*domain.Order, error) {
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&OrderModel{}).Where("id = ?", id)
		if from != "" {
			q = q.Where("status = ?", string(from))
		}
		res := q.Updates(map[string]any{
			"status":     string(to),
			"updated_at": updatedAt,
		})
		if res.Error != nil {
			return fmt.Errorf("update order status %s: %w", id, res.Error)
		}
		if res.RowsAffected == 0 {
			return domain.ErrInvalidStatusTransition
		}

		hist := OrderStatusHistoryModel{
			ID:         uuid.NewString(),
			OrderID:    id,
			FromStatus: string(from),
			ToStatus:   string(to),
			Reason:     reason,
			ChangedBy:  changedBy,
			CreatedAt:  updatedAt,
		}
		if err := tx.Create(&hist).Error; err != nil {
			return fmt.Errorf("insert status history: %w", err)
		}

		if outbox != nil {
			if err := tx.Create(toOutboxModel(outbox)).Error; err != nil {
				return fmt.Errorf("insert outbox event: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return r.GetByID(ctx, id)
}

// ProcessPaymentTx handles idempotent payment recording and late-payment auto-refunds
// inside a single ACID transaction.
func (r *PostgresOrderRepository) ProcessPaymentTx(ctx context.Context, input domain.PaymentInput, now time.Time) (*domain.PaymentResult, error) {
	var result *domain.PaymentResult

	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 1. Check payment idempotency (prevents double charge on webhook retries).
		var existingPayment PaymentModel
		if err := tx.First(&existingPayment, "idempotency_key = ? OR provider_ref_id = ?", input.IdempotencyKey, input.ProviderRefID).Error; err == nil {
			var ord OrderModel
			_ = tx.Preload("Items").First(&ord, "id = ?", existingPayment.OrderID).Error
			var ref RefundModel
			refundCreated := tx.First(&ref, "payment_id = ?", existingPayment.ID).Error == nil
			result = &domain.PaymentResult{
				OrderID:       existingPayment.OrderID,
				PaymentID:     existingPayment.ID,
				PaymentStatus: existingPayment.Status,
				OrderStatus:   domain.OrderStatus(ord.Status),
				RefundID:      ref.ID,
				RefundCreated: refundCreated,
				Message:       "idempotent replay: payment already processed",
			}
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return fmt.Errorf("check payment idempotency: %w", err)
		}

		// 2. Load order with items.
		var ord OrderModel
		if err := tx.Preload("Items").First(&ord, "id = ?", input.OrderID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrOrderNotFound
			}
			return fmt.Errorf("load order for payment: %w", err)
		}

		if input.AmountMinor != ord.GrandTotalMinor {
			return fmt.Errorf("%w: expected %d, got %d", domain.ErrPaymentAmountMismatch, ord.GrandTotalMinor, input.AmountMinor)
		}

		// 3. Record payment.
		paidAt := now
		pmt := PaymentModel{
			ID:             uuid.NewString(),
			OrderID:        ord.ID,
			PaymentMethod:  input.PaymentMethod,
			Provider:       input.Provider,
			ProviderRefID:  input.ProviderRefID,
			IdempotencyKey: input.IdempotencyKey,
			AmountMinor:    input.AmountMinor,
			Status:         "PAID",
			PaidAt:         &paidAt,
			CreatedAt:      now,
		}
		if err := tx.Create(&pmt).Error; err != nil {
			return fmt.Errorf("insert payment: %w", err)
		}

		domainOrd := toDomainOrder(&ord)

		// 4a. Late payment scenario: order already EXPIRED or CANCELLED -> create auto-refund record.
		if ord.Status == string(domain.StatusExpired) || ord.Status == string(domain.StatusCancelled) {
			refund := RefundModel{
				ID:          uuid.NewString(),
				PaymentID:   pmt.ID,
				OrderID:     ord.ID,
				AmountMinor: pmt.AmountMinor,
				Reason:      fmt.Sprintf("late payment received after order status became %s", ord.Status),
				Status:      "PENDING_REFUND",
				CreatedAt:   now,
			}
			if err := tx.Create(&refund).Error; err != nil {
				return fmt.Errorf("insert late-payment refund: %w", err)
			}

			evt := events.OrderEvent{
				EventID:         uuid.NewString(),
				EventType:       "ORDER_LATE_PAYMENT_REFUND",
				OrderID:         ord.ID,
				OrderNumber:     ord.OrderNumber,
				CustomerID:      ord.CustomerID,
				CustomerEmail:   ord.CustomerEmail,
				Status:          ord.Status,
				GrandTotalMinor: ord.GrandTotalMinor,
				Currency:        ord.Currency,
				Reason:          refund.Reason,
				RequestID:       input.RequestID,
				OccurredAt:      now,
			}
			payload, _ := json.Marshal(evt)
			if err := tx.Create(toOutboxModel(&domain.OutboxEvent{
				ID:            uuid.NewString(),
				AggregateType: "ORDER",
				AggregateID:   ord.ID,
				RoutingKey:    events.OrderLatePaymentRefundRoutingKey,
				Payload:       payload,
				RequestID:     input.RequestID,
				CreatedAt:     now,
			})).Error; err != nil {
				return fmt.Errorf("insert refund outbox event: %w", err)
			}

			result = &domain.PaymentResult{
				OrderID:       ord.ID,
				PaymentID:     pmt.ID,
				PaymentStatus: pmt.Status,
				OrderStatus:   domain.OrderStatus(ord.Status),
				RefundID:      refund.ID,
				RefundCreated: true,
				Message:       "late payment received after order closed; auto-refund created",
			}
			return nil
		}

		// 4b. Already paid order.
		if ord.Status != string(domain.StatusPendingPayment) {
			return fmt.Errorf("%w: order is already in status %s", domain.ErrInvalidStatusTransition, ord.Status)
		}

		// 4c. Happy path: PENDING_PAYMENT -> PAID.
		if err := tx.Model(&OrderModel{}).Where("id = ?", ord.ID).Updates(map[string]any{
			"status":     string(domain.StatusPaid),
			"updated_at": now,
		}).Error; err != nil {
			return fmt.Errorf("update order to PAID: %w", err)
		}

		hist := OrderStatusHistoryModel{
			ID:         uuid.NewString(),
			OrderID:    ord.ID,
			FromStatus: string(domain.StatusPendingPayment),
			ToStatus:   string(domain.StatusPaid),
			Reason:     fmt.Sprintf("payment confirmed via %s (%s)", input.Provider, input.PaymentMethod),
			ChangedBy:  "payment-webhook",
			CreatedAt:  now,
		}
		if err := tx.Create(&hist).Error; err != nil {
			return fmt.Errorf("insert paid status history: %w", err)
		}

		evt := events.OrderEvent{
			EventID:         uuid.NewString(),
			EventType:       "ORDER_PAID",
			OrderID:         ord.ID,
			OrderNumber:     ord.OrderNumber,
			CustomerID:      ord.CustomerID,
			CustomerEmail:   ord.CustomerEmail,
			Status:          string(domain.StatusPaid),
			GrandTotalMinor: ord.GrandTotalMinor,
			Currency:        ord.Currency,
			RequestID:       input.RequestID,
			OccurredAt:      now,
		}
		payload, _ := json.Marshal(evt)
		if err := tx.Create(toOutboxModel(&domain.OutboxEvent{
			ID:            uuid.NewString(),
			AggregateType: "ORDER",
			AggregateID:   ord.ID,
			RoutingKey:    events.OrderPaidRoutingKey,
			Payload:       payload,
			RequestID:     input.RequestID,
			CreatedAt:     now,
		})).Error; err != nil {
			return fmt.Errorf("insert paid outbox event: %w", err)
		}

		result = &domain.PaymentResult{
			OrderID:            ord.ID,
			PaymentID:          pmt.ID,
			PaymentStatus:      pmt.Status,
			OrderStatus:        domain.StatusPaid,
			TransitionedToPaid: true,
			Items:              domainOrd.Items,
			Message:            "payment confirmed and order marked PAID",
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

func (r *PostgresOrderRepository) ListExpiredPending(ctx context.Context, now time.Time, limit int) ([]domain.Order, error) {
	if limit <= 0 {
		limit = 20
	}
	var models []OrderModel
	if err := r.db.WithContext(ctx).
		Preload("Items").
		Where("status = ? AND expires_at <= ?", string(domain.StatusPendingPayment), now).
		Order("expires_at ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list expired pending orders: %w", err)
	}
	orders := make([]domain.Order, 0, len(models))
	for i := range models {
		orders = append(orders, *toDomainOrder(&models[i]))
	}
	return orders, nil
}

func (r *PostgresOrderRepository) CreateVoucher(ctx context.Context, v *domain.Voucher) error {
	model := VoucherModel{
		ID:               v.ID,
		Code:             v.Code,
		DiscountType:     v.DiscountType,
		DiscountValue:    v.DiscountValue,
		MinPurchaseMinor: v.MinPurchaseMinor,
		MaxDiscountMinor: v.MaxDiscountMinor,
		Quota:            v.Quota,
		UsedCount:        v.UsedCount,
		StartsAt:         v.StartsAt,
		ExpiresAt:        v.ExpiresAt,
		CreatedAt:        v.CreatedAt,
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		return fmt.Errorf("create voucher: %w", err)
	}
	return nil
}

func (r *PostgresOrderRepository) GetVoucherByCode(ctx context.Context, code string) (*domain.Voucher, error) {
	var m VoucherModel
	err := r.db.WithContext(ctx).First(&m, "code = ?", code).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrVoucherInvalid
		}
		return nil, fmt.Errorf("get voucher %s: %w", code, err)
	}
	return &domain.Voucher{
		ID:               m.ID,
		Code:             m.Code,
		DiscountType:     m.DiscountType,
		DiscountValue:    m.DiscountValue,
		MinPurchaseMinor: m.MinPurchaseMinor,
		MaxDiscountMinor: m.MaxDiscountMinor,
		Quota:            m.Quota,
		UsedCount:        m.UsedCount,
		StartsAt:         m.StartsAt,
		ExpiresAt:        m.ExpiresAt,
		CreatedAt:        m.CreatedAt,
	}, nil
}

func (r *PostgresOrderRepository) FetchUnpublishedOutbox(ctx context.Context, limit int) ([]domain.OutboxEvent, error) {
	if limit <= 0 {
		limit = 25
	}
	var models []OutboxEventModel
	if err := r.db.WithContext(ctx).
		Where("published_at IS NULL").
		Order("created_at ASC").
		Limit(limit).
		Find(&models).Error; err != nil {
		return nil, fmt.Errorf("fetch unpublished outbox: %w", err)
	}
	out := make([]domain.OutboxEvent, 0, len(models))
	for _, m := range models {
		out = append(out, domain.OutboxEvent{
			ID:            m.ID,
			AggregateType: m.AggregateType,
			AggregateID:   m.AggregateID,
			RoutingKey:    m.RoutingKey,
			Payload:       []byte(m.Payload),
			RequestID:     m.RequestID,
			Attempts:      m.Attempts,
			PublishedAt:   m.PublishedAt,
			CreatedAt:     m.CreatedAt,
		})
	}
	return out, nil
}

func (r *PostgresOrderRepository) MarkOutboxPublished(ctx context.Context, id string, publishedAt time.Time) error {
	return r.db.WithContext(ctx).
		Model(&OutboxEventModel{}).
		Where("id = ?", id).
		Update("published_at", publishedAt).Error
}

func (r *PostgresOrderRepository) IncrementOutboxAttempt(ctx context.Context, id string) error {
	return r.db.WithContext(ctx).
		Model(&OutboxEventModel{}).
		Where("id = ?", id).
		UpdateColumn("attempts", gorm.Expr("attempts + 1")).Error
}

func toOutboxModel(evt *domain.OutboxEvent) *OutboxEventModel {
	return &OutboxEventModel{
		ID:            evt.ID,
		AggregateType: evt.AggregateType,
		AggregateID:   evt.AggregateID,
		RoutingKey:    evt.RoutingKey,
		Payload:       string(evt.Payload),
		RequestID:     evt.RequestID,
		Attempts:      evt.Attempts,
		PublishedAt:   evt.PublishedAt,
		CreatedAt:     evt.CreatedAt,
	}
}

func toOrderModel(order *domain.Order) OrderModel {
	var idemKey *string
	if strings.TrimSpace(order.IdempotencyKey) != "" {
		k := strings.TrimSpace(order.IdempotencyKey)
		idemKey = &k
	}
	addrBytes, _ := json.Marshal(order.ShippingAddress)
	if len(addrBytes) == 0 {
		addrBytes = []byte("{}")
	}

	items := make([]OrderItemModel, 0, len(order.Items))
	for _, it := range order.Items {
		items = append(items, OrderItemModel{
			ID:                  it.ID,
			OrderID:             it.OrderID,
			VariantID:           it.VariantID,
			ProductNameSnapshot: it.ProductNameSnapshot,
			SKUSnapshot:         it.SKUSnapshot,
			UnitPriceSnapshot:   it.UnitPriceMinor,
			Quantity:            it.Quantity,
			SubtotalMinor:       it.SubtotalMinor,
		})
	}

	return OrderModel{
		ID:                      order.ID,
		OrderNumber:             order.OrderNumber,
		CustomerID:              order.CustomerID,
		CustomerEmail:           order.CustomerEmail,
		IdempotencyKey:          idemKey,
		Status:                  string(order.Status),
		SubtotalMinor:           order.SubtotalMinor,
		DiscountMinor:           order.DiscountMinor,
		ShippingFeeMinor:        order.ShippingFeeMinor,
		TaxMinor:                order.TaxMinor,
		GrandTotalMinor:         order.GrandTotalMinor,
		Currency:                order.Currency,
		VoucherCode:             order.VoucherCode,
		ShippingAddressSnapshot: string(addrBytes),
		Items:                   items,
		ExpiresAt:               order.ExpiresAt,
		CreatedAt:               order.CreatedAt,
		UpdatedAt:               order.UpdatedAt,
	}
}

func toDomainOrder(m *OrderModel) *domain.Order {
	var addr domain.ShippingAddress
	_ = json.Unmarshal([]byte(m.ShippingAddressSnapshot), &addr)

	items := make([]domain.OrderItem, 0, len(m.Items))
	for _, it := range m.Items {
		items = append(items, domain.OrderItem{
			ID:                  it.ID,
			OrderID:             it.OrderID,
			VariantID:           it.VariantID,
			ProductNameSnapshot: it.ProductNameSnapshot,
			SKUSnapshot:         it.SKUSnapshot,
			UnitPriceMinor:      it.UnitPriceSnapshot,
			Quantity:            it.Quantity,
			SubtotalMinor:       it.SubtotalMinor,
		})
	}

	idem := ""
	if m.IdempotencyKey != nil {
		idem = *m.IdempotencyKey
	}

	return &domain.Order{
		ID:               m.ID,
		OrderNumber:      m.OrderNumber,
		CustomerID:       m.CustomerID,
		CustomerEmail:    m.CustomerEmail,
		IdempotencyKey:   idem,
		Status:           domain.OrderStatus(m.Status),
		SubtotalMinor:    m.SubtotalMinor,
		DiscountMinor:    m.DiscountMinor,
		ShippingFeeMinor: m.ShippingFeeMinor,
		TaxMinor:         m.TaxMinor,
		GrandTotalMinor:  m.GrandTotalMinor,
		Currency:         m.Currency,
		VoucherCode:      m.VoucherCode,
		ShippingAddress:  addr,
		Items:            items,
		ExpiresAt:        m.ExpiresAt,
		CreatedAt:        m.CreatedAt,
		UpdatedAt:        m.UpdatedAt,
	}
}
