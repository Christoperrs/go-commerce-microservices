package usecase

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/pkg/events"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/domain"
)

const (
	defaultCurrency        = "IDR"
	defaultFlatShippingFee = int64(15000)
	defaultTaxRatePercent  = int64(11)
)

type requestIDKey struct{}

func WithRequestID(ctx context.Context, reqID string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, reqID)
}

func RequestIDFromContext(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDKey{}).(string); ok {
		return v
	}
	return ""
}

// CreateOrderItemInput carries only variant ID and quantity — pricing is fetched
// authoritatively from catalog-service to prevent client-side price tampering.
type CreateOrderItemInput struct {
	VariantID string
	Quantity  int32
}

type CreateOrderInput struct {
	CustomerID      string
	CustomerEmail   string
	IdempotencyKey  string
	VoucherCode     string
	ShippingAddress domain.ShippingAddress
	Items           []CreateOrderItemInput
}

type CreateVoucherInput struct {
	Code             string
	DiscountType     string
	DiscountValue    int64
	MinPurchaseMinor int64
	MaxDiscountMinor int64
	Quota            int32
	StartsAt         time.Time
	ExpiresAt        time.Time
}

type OrderUsecase struct {
	repo       domain.OrderRepository
	catalog    domain.CatalogClient
	paymentTTL time.Duration
	log        *zap.Logger
	nowFn      func() time.Time
}

func NewOrderUsecase(
	repo domain.OrderRepository,
	catalog domain.CatalogClient,
	paymentTTL time.Duration,
	log *zap.Logger,
) *OrderUsecase {
	if paymentTTL <= 0 {
		paymentTTL = 15 * time.Minute
	}
	if log == nil {
		log = zap.NewNop()
	}
	return &OrderUsecase{
		repo:       repo,
		catalog:    catalog,
		paymentTTL: paymentTTL,
		log:        log,
		nowFn:      func() time.Time { return time.Now().UTC() },
	}
}

// CreateOrder implements the checkout Saga:
// 1. Idempotency lookup
// 2. Authoritative SKU price lookup from catalog-service
// 3. Voucher validation & integer minor-unit pricing (subtotal, discount, shipping, tax)
// 4. Atomic stock reservation in catalog-service
// 5. ACID order + status history + voucher usage + outbox event commit
// 6. Compensating ReleaseStock if step 5 fails.
func (u *OrderUsecase) CreateOrder(ctx context.Context, input CreateOrderInput) (*domain.Order, error) {
	customerID := strings.TrimSpace(input.CustomerID)
	customerEmail := strings.TrimSpace(input.CustomerEmail)
	idemKey := strings.TrimSpace(input.IdempotencyKey)
	voucherCode := strings.ToUpper(strings.TrimSpace(input.VoucherCode))

	if customerID == "" {
		return nil, fmt.Errorf("%w: customer_id is required", domain.ErrInvalidOrder)
	}
	if customerEmail == "" || !strings.Contains(customerEmail, "@") {
		return nil, fmt.Errorf("%w: valid customer_email is required", domain.ErrInvalidOrder)
	}
	if len(input.Items) == 0 {
		return nil, fmt.Errorf("%w: at least one order item is required", domain.ErrInvalidOrder)
	}

	// 1. Idempotent replay check.
	if idemKey != "" {
		existing, err := u.repo.GetByIdempotencyKey(ctx, idemKey)
		if err == nil && existing != nil {
			return existing, nil
		}
		if err != nil && !errors.Is(err, domain.ErrOrderNotFound) {
			return nil, err
		}
	}

	// Aggregate duplicate variant IDs.
	qtyByVariant := make(map[string]int32, len(input.Items))
	variantIDs := make([]string, 0, len(input.Items))
	for i, it := range input.Items {
		vid := strings.TrimSpace(it.VariantID)
		if vid == "" {
			return nil, fmt.Errorf("%w: item[%d].variant_id is required", domain.ErrInvalidOrder, i)
		}
		if it.Quantity <= 0 {
			return nil, fmt.Errorf("%w: item[%d].quantity must be greater than zero", domain.ErrInvalidOrder, i)
		}
		if _, seen := qtyByVariant[vid]; !seen {
			variantIDs = append(variantIDs, vid)
		}
		qtyByVariant[vid] += it.Quantity
	}

	// 2. Fetch authoritative SKU snapshots from catalog-service.
	snapshots, err := u.catalog.GetVariantsByIDs(ctx, variantIDs)
	if err != nil {
		return nil, err
	}
	snapMap := make(map[string]domain.VariantSnapshot, len(snapshots))
	for _, s := range snapshots {
		snapMap[s.ID] = s
	}

	now := u.nowFn()
	orderID := uuid.NewString()
	orderNumber := fmt.Sprintf("ORD-%s-%s", now.Format("20060102"), strings.ToUpper(orderID[:8]))

	orderItems := make([]domain.OrderItem, 0, len(variantIDs))
	stockItems := make([]domain.StockItem, 0, len(variantIDs))
	var subtotal int64

	for _, vid := range variantIDs {
		snap, ok := snapMap[vid]
		if !ok || !snap.IsActive {
			return nil, fmt.Errorf("%w: variant %s not found or inactive", domain.ErrInvalidOrder, vid)
		}
		qty := qtyByVariant[vid]
		lineSub := snap.PriceMinor * int64(qty)
		subtotal += lineSub

		orderItems = append(orderItems, domain.OrderItem{
			ID:                  uuid.NewString(),
			OrderID:             orderID,
			VariantID:           vid,
			ProductNameSnapshot: snap.ProductName,
			SKUSnapshot:         snap.SKU,
			UnitPriceMinor:      snap.PriceMinor,
			Quantity:            qty,
			SubtotalMinor:       lineSub,
		})
		stockItems = append(stockItems, domain.StockItem{
			VariantID: vid,
			Quantity:  qty,
		})
	}

	// 3. Validate voucher & compute totals in integer minor units.
	var voucher *domain.Voucher
	var discount int64
	if voucherCode != "" {
		v, err := u.repo.GetVoucherByCode(ctx, voucherCode)
		if err != nil {
			return nil, fmt.Errorf("%w: code %q not found", domain.ErrVoucherInvalid, voucherCode)
		}
		discount, err = calculateVoucherDiscount(v, subtotal, now)
		if err != nil {
			return nil, err
		}
		voucher = v
	}

	taxable := subtotal - discount
	if taxable < 0 {
		taxable = 0
	}
	tax := (taxable * defaultTaxRatePercent) / 100
	shipping := defaultFlatShippingFee
	grandTotal := taxable + tax + shipping

	order := &domain.Order{
		ID:               orderID,
		OrderNumber:      orderNumber,
		CustomerID:       customerID,
		CustomerEmail:    customerEmail,
		IdempotencyKey:   idemKey,
		Status:           domain.StatusPendingPayment,
		SubtotalMinor:    subtotal,
		DiscountMinor:    discount,
		ShippingFeeMinor: shipping,
		TaxMinor:         tax,
		GrandTotalMinor:  grandTotal,
		Currency:         defaultCurrency,
		VoucherCode:      voucherCode,
		ShippingAddress:  input.ShippingAddress,
		Items:            orderItems,
		ExpiresAt:        now.Add(u.paymentTTL),
		CreatedAt:        now,
		UpdatedAt:        now,
	}

	// 4. Reserve stock atomically in catalog-service.
	if err := u.catalog.ReserveStock(ctx, orderID, stockItems); err != nil {
		return nil, err
	}

	reqID := RequestIDFromContext(ctx)
	evtPayload, _ := json.Marshal(events.OrderEvent{
		EventID:         uuid.NewString(),
		EventType:       "ORDER_CREATED",
		OrderID:         order.ID,
		OrderNumber:     order.OrderNumber,
		CustomerID:      order.CustomerID,
		CustomerEmail:   order.CustomerEmail,
		Status:          string(order.Status),
		GrandTotalMinor: order.GrandTotalMinor,
		Currency:        order.Currency,
		RequestID:       reqID,
		OccurredAt:      now,
	})
	outbox := &domain.OutboxEvent{
		ID:            uuid.NewString(),
		AggregateType: "ORDER",
		AggregateID:   order.ID,
		RoutingKey:    events.OrderCreatedRoutingKey,
		Payload:       evtPayload,
		RequestID:     reqID,
		CreatedAt:     now,
	}

	// 5. Commit order + outbox atomically. On failure, execute Saga compensation.
	if err := u.repo.CreateWithOutbox(ctx, order, voucher, outbox); err != nil {
		if compErr := u.catalog.ReleaseStock(context.Background(), orderID, stockItems); compErr != nil {
			u.log.Error("saga compensation ReleaseStock failed",
				zap.String("order_id", orderID),
				zap.Error(compErr),
			)
		}
		return nil, err
	}

	return order, nil
}

func (u *OrderUsecase) GetOrder(ctx context.Context, id string) (*domain.Order, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("%w: id is required", domain.ErrInvalidOrder)
	}
	return u.repo.GetByID(ctx, id)
}

func (u *OrderUsecase) ListOrders(ctx context.Context, filter domain.ListFilter) (*domain.ListResult, error) {
	filter.CustomerID = strings.TrimSpace(filter.CustomerID)
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.PageSize <= 0 || filter.PageSize > 100 {
		filter.PageSize = 20
	}
	return u.repo.List(ctx, filter)
}

func (u *OrderUsecase) UpdateOrderStatus(ctx context.Context, id string, nextStatus domain.OrderStatus) (*domain.Order, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("%w: id is required", domain.ErrInvalidOrder)
	}
	nextStatus = domain.OrderStatus(strings.ToUpper(strings.TrimSpace(string(nextStatus))))
	if !nextStatus.IsValid() {
		return nil, fmt.Errorf("%w: unknown status %q", domain.ErrInvalidOrder, nextStatus)
	}

	existing, err := u.repo.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if !existing.Status.CanTransitionTo(nextStatus) {
		return nil, fmt.Errorf("%w: cannot transition from %s to %s", domain.ErrInvalidStatusTransition, existing.Status, nextStatus)
	}

	// Release reserved stock when cancelling an unpaid order.
	if existing.Status == domain.StatusPendingPayment && nextStatus == domain.StatusCancelled {
		stockItems := toStockItems(existing.Items)
		if err := u.catalog.ReleaseStock(ctx, existing.ID, stockItems); err != nil {
			return nil, err
		}
	}

	now := u.nowFn()
	reqID := RequestIDFromContext(ctx)
	evtPayload, _ := json.Marshal(events.OrderEvent{
		EventID:         uuid.NewString(),
		EventType:       "ORDER_STATUS_UPDATED",
		OrderID:         existing.ID,
		OrderNumber:     existing.OrderNumber,
		CustomerID:      existing.CustomerID,
		CustomerEmail:   existing.CustomerEmail,
		Status:          string(nextStatus),
		GrandTotalMinor: existing.GrandTotalMinor,
		Currency:        existing.Currency,
		RequestID:       reqID,
		OccurredAt:      now,
	})
	outbox := &domain.OutboxEvent{
		ID:            uuid.NewString(),
		AggregateType: "ORDER",
		AggregateID:   existing.ID,
		RoutingKey:    events.OrderStatusUpdatedRoutingKey,
		Payload:       evtPayload,
		RequestID:     reqID,
		CreatedAt:     now,
	}

	return u.repo.UpdateStatusWithOutbox(ctx, id, existing.Status, nextStatus, "status updated", "api", now, outbox)
}

func (u *OrderUsecase) CreateVoucher(ctx context.Context, input CreateVoucherInput) (*domain.Voucher, error) {
	code := strings.ToUpper(strings.TrimSpace(input.Code))
	dtype := strings.ToUpper(strings.TrimSpace(input.DiscountType))
	if code == "" {
		return nil, fmt.Errorf("%w: voucher code is required", domain.ErrVoucherInvalid)
	}
	if dtype != "PERCENT" && dtype != "FIXED" {
		return nil, fmt.Errorf("%w: discount_type must be PERCENT or FIXED", domain.ErrVoucherInvalid)
	}
	if input.DiscountValue <= 0 {
		return nil, fmt.Errorf("%w: discount_value must be positive", domain.ErrVoucherInvalid)
	}
	if dtype == "PERCENT" && input.DiscountValue > 100 {
		return nil, fmt.Errorf("%w: percent discount cannot exceed 100", domain.ErrVoucherInvalid)
	}
	if input.Quota <= 0 {
		return nil, fmt.Errorf("%w: quota must be positive", domain.ErrVoucherInvalid)
	}
	if !input.ExpiresAt.After(input.StartsAt) {
		return nil, fmt.Errorf("%w: expires_at must be after starts_at", domain.ErrVoucherInvalid)
	}

	v := &domain.Voucher{
		ID:               uuid.NewString(),
		Code:             code,
		DiscountType:     dtype,
		DiscountValue:    input.DiscountValue,
		MinPurchaseMinor: input.MinPurchaseMinor,
		MaxDiscountMinor: input.MaxDiscountMinor,
		Quota:            input.Quota,
		UsedCount:        0,
		StartsAt:         input.StartsAt.UTC(),
		ExpiresAt:        input.ExpiresAt.UTC(),
		CreatedAt:        u.nowFn(),
	}
	if err := u.repo.CreateVoucher(ctx, v); err != nil {
		return nil, err
	}
	return v, nil
}

// ProcessPayment records an idempotent payment and commits reserved inventory
// when transitioning PENDING_PAYMENT -> PAID. Late payments on expired/cancelled
// orders automatically create a PENDING_REFUND record.
func (u *OrderUsecase) ProcessPayment(ctx context.Context, input domain.PaymentInput) (*domain.PaymentResult, error) {
	input.OrderID = strings.TrimSpace(input.OrderID)
	input.IdempotencyKey = strings.TrimSpace(input.IdempotencyKey)
	input.ProviderRefID = strings.TrimSpace(input.ProviderRefID)
	if input.OrderID == "" {
		return nil, fmt.Errorf("%w: order_id is required", domain.ErrInvalidOrder)
	}
	if input.IdempotencyKey == "" {
		return nil, fmt.Errorf("%w: idempotency_key is required", domain.ErrInvalidOrder)
	}
	if input.ProviderRefID == "" {
		input.ProviderRefID = "ref-" + uuid.NewString()
	}
	if input.RequestID == "" {
		input.RequestID = RequestIDFromContext(ctx)
	}

	res, err := u.repo.ProcessPaymentTx(ctx, input, u.nowFn())
	if err != nil {
		return nil, err
	}

	if res.TransitionedToPaid && len(res.Items) > 0 {
		if err := u.catalog.CommitStock(ctx, res.OrderID, toStockItems(res.Items)); err != nil {
			u.log.Error("failed to commit stock after payment confirmation",
				zap.String("order_id", res.OrderID),
				zap.String("payment_id", res.PaymentID),
				zap.Error(err),
			)
		}
	}

	return res, nil
}

func calculateVoucherDiscount(v *domain.Voucher, subtotal int64, now time.Time) (int64, error) {
	if now.Before(v.StartsAt) || now.After(v.ExpiresAt) {
		return 0, fmt.Errorf("%w: voucher is outside valid date window", domain.ErrVoucherInvalid)
	}
	if v.UsedCount >= v.Quota {
		return 0, fmt.Errorf("%w: voucher quota exhausted", domain.ErrVoucherInvalid)
	}
	if subtotal < v.MinPurchaseMinor {
		return 0, fmt.Errorf("%w: minimum purchase %d not met", domain.ErrVoucherInvalid, v.MinPurchaseMinor)
	}

	var discount int64
	if v.DiscountType == "PERCENT" {
		discount = (subtotal * v.DiscountValue) / 100
		if v.MaxDiscountMinor > 0 && discount > v.MaxDiscountMinor {
			discount = v.MaxDiscountMinor
		}
	} else {
		discount = v.DiscountValue
	}
	if discount > subtotal {
		discount = subtotal
	}
	return discount, nil
}

func toStockItems(items []domain.OrderItem) []domain.StockItem {
	out := make([]domain.StockItem, 0, len(items))
	for _, it := range items {
		out = append(out, domain.StockItem{
			VariantID: it.VariantID,
			Quantity:  it.Quantity,
		})
	}
	return out
}
