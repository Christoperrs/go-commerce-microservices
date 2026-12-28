package domain

import (
	"context"
	"errors"
	"time"
)

// OrderStatus represents the lifecycle state of an order.
type OrderStatus string

const (
	StatusPendingPayment OrderStatus = "PENDING_PAYMENT"
	StatusPaid           OrderStatus = "PAID"
	StatusShipped        OrderStatus = "SHIPPED"
	StatusDelivered      OrderStatus = "DELIVERED"
	StatusCancelled      OrderStatus = "CANCELLED"
	StatusExpired        OrderStatus = "EXPIRED"
)

var (
	// ErrOrderNotFound is returned when an order does not exist in storage.
	ErrOrderNotFound = errors.New("order not found")
	// ErrInvalidOrder is returned when order input fails domain validation.
	ErrInvalidOrder = errors.New("invalid order")
	// ErrInvalidStatusTransition is returned when an illegal status change is requested.
	ErrInvalidStatusTransition = errors.New("invalid order status transition")
	// ErrInsufficientStock is returned when catalog-service rejects a reservation.
	ErrInsufficientStock = errors.New("insufficient stock")
	// ErrVoucherInvalid is returned when a voucher code is missing, expired, exhausted, or ineligible.
	ErrVoucherInvalid = errors.New("voucher invalid")
	// ErrPaymentAmountMismatch is returned when payment amount does not equal grand_total_minor.
	ErrPaymentAmountMismatch = errors.New("payment amount mismatch")
)

var allowedTransitions = map[OrderStatus]map[OrderStatus]bool{
	StatusPendingPayment: {
		StatusPaid:      true,
		StatusCancelled: true,
		StatusExpired:   true,
	},
	StatusPaid: {
		StatusShipped:   true,
		StatusCancelled: true,
	},
	StatusShipped: {
		StatusDelivered: true,
	},
	StatusDelivered: {},
	StatusCancelled: {},
	StatusExpired:   {},
}

func (s OrderStatus) CanTransitionTo(next OrderStatus) bool {
	targets, ok := allowedTransitions[s]
	if !ok {
		return false
	}
	return targets[next]
}

func (s OrderStatus) IsValid() bool {
	_, ok := allowedTransitions[s]
	return ok
}

// ShippingAddress is stored as an immutable JSONB snapshot on the order.
type ShippingAddress struct {
	RecipientName string `json:"recipient_name"`
	Phone         string `json:"phone"`
	Street        string `json:"street"`
	City          string `json:"city"`
	Province      string `json:"province"`
	PostalCode    string `json:"postal_code"`
}

// OrderItem holds an immutable snapshot of SKU details and integer minor-unit pricing.
type OrderItem struct {
	ID                  string
	OrderID             string
	VariantID           string
	ProductNameSnapshot string
	SKUSnapshot         string
	UnitPriceMinor      int64
	Quantity            int32
	SubtotalMinor       int64
}

// Order is the aggregate root managed by order-service.
type Order struct {
	ID              string
	OrderNumber     string
	CustomerID      string
	CustomerEmail   string
	IdempotencyKey  string
	Status          OrderStatus
	SubtotalMinor   int64
	DiscountMinor   int64
	ShippingFeeMinor int64
	TaxMinor        int64
	GrandTotalMinor int64
	Currency        string
	VoucherCode     string
	ShippingAddress ShippingAddress
	Items           []OrderItem
	ExpiresAt       time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// Voucher represents a promotional discount code with atomic quota tracking.
type Voucher struct {
	ID               string
	Code             string
	DiscountType     string // PERCENT | FIXED
	DiscountValue    int64
	MinPurchaseMinor int64
	MaxDiscountMinor int64
	Quota            int32
	UsedCount        int32
	StartsAt         time.Time
	ExpiresAt        time.Time
	CreatedAt        time.Time
}

// OutboxEvent is persisted atomically alongside order mutations for reliable RabbitMQ delivery.
type OutboxEvent struct {
	ID            string
	AggregateType string
	AggregateID   string
	RoutingKey    string
	Payload       []byte
	RequestID     string
	Attempts      int
	PublishedAt   *time.Time
	CreatedAt     time.Time
}

// PaymentInput carries payment gateway / webhook data into ProcessPaymentTx.
type PaymentInput struct {
	OrderID        string
	PaymentMethod  string
	Provider       string
	ProviderRefID  string
	IdempotencyKey string
	AmountMinor    int64
	RequestID      string
}

// PaymentResult reports the outcome of a payment (including auto-refund on late payment).
type PaymentResult struct {
	OrderID           string
	PaymentID         string
	PaymentStatus     string
	OrderStatus       OrderStatus
	RefundID          string
	RefundCreated     bool
	TransitionedToPaid bool
	Items             []OrderItem
	Message           string
}

// VariantSnapshot is returned by catalog-service with authoritative price and SKU data.
type VariantSnapshot struct {
	ID          string
	ProductName string
	SKU         string
	PriceMinor  int64
	IsActive    bool
}

// StockItem identifies a variant and quantity for catalog reservation/release/commit calls.
type StockItem struct {
	VariantID string
	Quantity  int32
}

// ListFilter specifies filtering and pagination parameters for listing orders.
type ListFilter struct {
	CustomerID string
	Page       int32
	PageSize   int32
}

// ListResult contains a page of orders along with the total matching count.
type ListResult struct {
	Orders   []Order
	Total    int64
	Page     int32
	PageSize int32
}

// OrderRepository defines ACID SQL persistence operations for order-service.
type OrderRepository interface {
	GetByIdempotencyKey(ctx context.Context, key string) (*Order, error)
	CreateWithOutbox(ctx context.Context, order *Order, voucher *Voucher, outbox *OutboxEvent) error
	GetByID(ctx context.Context, id string) (*Order, error)
	List(ctx context.Context, filter ListFilter) (*ListResult, error)
	UpdateStatusWithOutbox(ctx context.Context, id string, from, to OrderStatus, reason, changedBy string, updatedAt time.Time, outbox *OutboxEvent) (*Order, error)
	ProcessPaymentTx(ctx context.Context, input PaymentInput, now time.Time) (*PaymentResult, error)
	ListExpiredPending(ctx context.Context, now time.Time, limit int) ([]Order, error)
	CreateVoucher(ctx context.Context, voucher *Voucher) error
	GetVoucherByCode(ctx context.Context, code string) (*Voucher, error)
	FetchUnpublishedOutbox(ctx context.Context, limit int) ([]OutboxEvent, error)
	MarkOutboxPublished(ctx context.Context, id string, publishedAt time.Time) error
	IncrementOutboxAttempt(ctx context.Context, id string) error
}

// CatalogClient abstracts synchronous gRPC calls to catalog-service.
type CatalogClient interface {
	GetVariantsByIDs(ctx context.Context, ids []string) ([]VariantSnapshot, error)
	ReserveStock(ctx context.Context, orderID string, items []StockItem) error
	ReleaseStock(ctx context.Context, orderID string, items []StockItem) error
	CommitStock(ctx context.Context, orderID string, items []StockItem) error
}

// OutboxPublisher publishes raw serialized event payloads to RabbitMQ.
type OutboxPublisher interface {
	PublishRaw(ctx context.Context, routingKey string, payload []byte, requestID string) error
}
