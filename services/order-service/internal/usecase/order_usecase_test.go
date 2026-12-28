package usecase_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/usecase"
)

type fakeOrderRepo struct {
	orders         map[string]*domain.Order
	byIdem         map[string]*domain.Order
	vouchers       map[string]*domain.Voucher
	outboxEvents   []*domain.OutboxEvent
	failCreate     error
	lateRefundMade bool
}

func newFakeOrderRepo() *fakeOrderRepo {
	return &fakeOrderRepo{
		orders:   make(map[string]*domain.Order),
		byIdem:   make(map[string]*domain.Order),
		vouchers: make(map[string]*domain.Voucher),
	}
}

func (f *fakeOrderRepo) GetByIdempotencyKey(_ context.Context, key string) (*domain.Order, error) {
	if o, ok := f.byIdem[key]; ok {
		return o, nil
	}
	return nil, domain.ErrOrderNotFound
}

func (f *fakeOrderRepo) CreateWithOutbox(_ context.Context, order *domain.Order, v *domain.Voucher, outbox *domain.OutboxEvent) error {
	if f.failCreate != nil {
		return f.failCreate
	}
	if v != nil {
		v.UsedCount++
	}
	cp := *order
	f.orders[order.ID] = &cp
	if order.IdempotencyKey != "" {
		f.byIdem[order.IdempotencyKey] = &cp
	}
	f.outboxEvents = append(f.outboxEvents, outbox)
	return nil
}

func (f *fakeOrderRepo) GetByID(_ context.Context, id string) (*domain.Order, error) {
	o, ok := f.orders[id]
	if !ok {
		return nil, domain.ErrOrderNotFound
	}
	cp := *o
	return &cp, nil
}

func (f *fakeOrderRepo) List(_ context.Context, filter domain.ListFilter) (*domain.ListResult, error) {
	return &domain.ListResult{Page: filter.Page, PageSize: filter.PageSize}, nil
}

func (f *fakeOrderRepo) UpdateStatusWithOutbox(_ context.Context, id string, _, to domain.OrderStatus, _, _ string, updatedAt time.Time, outbox *domain.OutboxEvent) (*domain.Order, error) {
	o, ok := f.orders[id]
	if !ok {
		return nil, domain.ErrOrderNotFound
	}
	o.Status = to
	o.UpdatedAt = updatedAt
	f.outboxEvents = append(f.outboxEvents, outbox)
	cp := *o
	return &cp, nil
}

func (f *fakeOrderRepo) ProcessPaymentTx(_ context.Context, input domain.PaymentInput, _ time.Time) (*domain.PaymentResult, error) {
	o, ok := f.orders[input.OrderID]
	if !ok {
		return nil, domain.ErrOrderNotFound
	}
	if input.AmountMinor != o.GrandTotalMinor {
		return nil, domain.ErrPaymentAmountMismatch
	}
	if o.Status == domain.StatusExpired || o.Status == domain.StatusCancelled {
		f.lateRefundMade = true
		return &domain.PaymentResult{
			OrderID:       o.ID,
			PaymentID:     "pmt-late",
			PaymentStatus: "PAID",
			OrderStatus:   o.Status,
			RefundID:      "ref-1",
			RefundCreated: true,
			Message:       "late payment refund created",
		}, nil
	}
	o.Status = domain.StatusPaid
	return &domain.PaymentResult{
		OrderID:            o.ID,
		PaymentID:          "pmt-1",
		PaymentStatus:      "PAID",
		OrderStatus:        domain.StatusPaid,
		TransitionedToPaid: true,
		Items:              o.Items,
		Message:            "paid",
	}, nil
}

func (f *fakeOrderRepo) ListExpiredPending(_ context.Context, _ time.Time, _ int) ([]domain.Order, error) {
	return nil, nil
}

func (f *fakeOrderRepo) CreateVoucher(_ context.Context, v *domain.Voucher) error {
	f.vouchers[v.Code] = v
	return nil
}

func (f *fakeOrderRepo) GetVoucherByCode(_ context.Context, code string) (*domain.Voucher, error) {
	v, ok := f.vouchers[code]
	if !ok {
		return nil, domain.ErrVoucherInvalid
	}
	return v, nil
}

func (f *fakeOrderRepo) FetchUnpublishedOutbox(_ context.Context, _ int) ([]domain.OutboxEvent, error) {
	return nil, nil
}

func (f *fakeOrderRepo) MarkOutboxPublished(_ context.Context, _ string, _ time.Time) error {
	return nil
}

func (f *fakeOrderRepo) IncrementOutboxAttempt(_ context.Context, _ string) error {
	return nil
}

type fakeCatalogClient struct {
	variants     map[string]domain.VariantSnapshot
	reserveCalls int
	releaseCalls int
	commitCalls  int
}

func (c *fakeCatalogClient) GetVariantsByIDs(_ context.Context, ids []string) ([]domain.VariantSnapshot, error) {
	out := make([]domain.VariantSnapshot, 0, len(ids))
	for _, id := range ids {
		if v, ok := c.variants[id]; ok {
			out = append(out, v)
		}
	}
	return out, nil
}

func (c *fakeCatalogClient) ReserveStock(_ context.Context, _ string, _ []domain.StockItem) error {
	c.reserveCalls++
	return nil
}

func (c *fakeCatalogClient) ReleaseStock(_ context.Context, _ string, _ []domain.StockItem) error {
	c.releaseCalls++
	return nil
}

func (c *fakeCatalogClient) CommitStock(_ context.Context, _ string, _ []domain.StockItem) error {
	c.commitCalls++
	return nil
}

func TestCreateOrder_VoucherAndPricingAndIdempotency(t *testing.T) {
	repo := newFakeOrderRepo()
	cat := &fakeCatalogClient{
		variants: map[string]domain.VariantSnapshot{
			"var-1": {ID: "var-1", ProductName: "Mechanical Keyboard", SKU: "KB-01", PriceMinor: 500000, IsActive: true},
		},
	}
	uc := usecase.NewOrderUsecase(repo, cat, 15*time.Minute, zap.NewNop())
	ctx := context.Background()

	_, err := uc.CreateVoucher(ctx, usecase.CreateVoucherInput{
		Code:             "HEMAT10",
		DiscountType:     "PERCENT",
		DiscountValue:    10,
		MinPurchaseMinor: 100000,
		MaxDiscountMinor: 100000,
		Quota:            5,
		StartsAt:         time.Now().Add(-time.Hour),
		ExpiresAt:        time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatalf("create voucher: %v", err)
	}

	input := usecase.CreateOrderInput{
		CustomerID:     "cust-1",
		CustomerEmail:  "alice@example.com",
		IdempotencyKey: "idem-key-1",
		VoucherCode:    "HEMAT10",
		Items:          []usecase.CreateOrderItemInput{{VariantID: "var-1", Quantity: 2}},
	}

	// subtotal=1,000,000, discount=100,000, taxable=900,000, tax(11%)=99,000, shipping=15,000 -> grandTotal=1,014,000
	ord, err := uc.CreateOrder(ctx, input)
	if err != nil {
		t.Fatalf("create order: %v", err)
	}
	if ord.GrandTotalMinor != 1014000 {
		t.Errorf("expected grand total 1014000, got %d", ord.GrandTotalMinor)
	}
	if ord.Status != domain.StatusPendingPayment {
		t.Errorf("expected PENDING_PAYMENT, got %s", ord.Status)
	}

	// Idempotent replay returns same order without reserving stock again
	ord2, err := uc.CreateOrder(ctx, input)
	if err != nil {
		t.Fatalf("idempotent replay: %v", err)
	}
	if ord2.ID != ord.ID {
		t.Errorf("expected same order id %s, got %s", ord.ID, ord2.ID)
	}
	if cat.reserveCalls != 1 {
		t.Errorf("expected 1 reserve call, got %d", cat.reserveCalls)
	}
}

func TestCreateOrder_SagaCompensationOnDBFailure(t *testing.T) {
	repo := newFakeOrderRepo()
	repo.failCreate = errors.New("db write failed")
	cat := &fakeCatalogClient{
		variants: map[string]domain.VariantSnapshot{
			"var-1": {ID: "var-1", ProductName: "Mouse", SKU: "MS-01", PriceMinor: 200000, IsActive: true},
		},
	}
	uc := usecase.NewOrderUsecase(repo, cat, 15*time.Minute, zap.NewNop())

	_, err := uc.CreateOrder(context.Background(), usecase.CreateOrderInput{
		CustomerID:    "cust-1",
		CustomerEmail: "bob@example.com",
		Items:         []usecase.CreateOrderItemInput{{VariantID: "var-1", Quantity: 1}},
	})
	if err == nil {
		t.Fatalf("expected error from db failure")
	}
	if cat.reserveCalls != 1 || cat.releaseCalls != 1 {
		t.Errorf("expected Saga compensation reserve=1 release=1, got reserve=%d release=%d", cat.reserveCalls, cat.releaseCalls)
	}
}

func TestProcessPayment_NormalAndLatePaymentRefund(t *testing.T) {
	repo := newFakeOrderRepo()
	cat := &fakeCatalogClient{
		variants: map[string]domain.VariantSnapshot{
			"var-1": {ID: "var-1", ProductName: "Keyboard", SKU: "KB-01", PriceMinor: 100000, IsActive: true},
		},
	}
	uc := usecase.NewOrderUsecase(repo, cat, 15*time.Minute, zap.NewNop())
	ctx := context.Background()

	ord, err := uc.CreateOrder(ctx, usecase.CreateOrderInput{
		CustomerID:    "cust-1",
		CustomerEmail: "alice@example.com",
		Items:         []usecase.CreateOrderItemInput{{VariantID: "var-1", Quantity: 1}},
	})
	if err != nil {
		t.Fatalf("create order: %v", err)
	}

	res, err := uc.ProcessPayment(ctx, domain.PaymentInput{
		OrderID:        ord.ID,
		PaymentMethod:  "QRIS",
		Provider:       "MIDTRANS",
		ProviderRefID:  "mid-1",
		IdempotencyKey: "pmt-idem-1",
		AmountMinor:    ord.GrandTotalMinor,
	})
	if err != nil {
		t.Fatalf("process payment: %v", err)
	}
	if res.OrderStatus != domain.StatusPaid || cat.commitCalls != 1 {
		t.Errorf("expected PAID and 1 commit call, got %s and %d", res.OrderStatus, cat.commitCalls)
	}

	// Simulate expired order receiving a late payment -> auto-refund created
	expiredOrd := &domain.Order{
		ID:              "ord-exp",
		OrderNumber:     "ORD-EXP",
		Status:          domain.StatusExpired,
		GrandTotalMinor: 50000,
	}
	repo.orders[expiredOrd.ID] = expiredOrd

	lateRes, err := uc.ProcessPayment(ctx, domain.PaymentInput{
		OrderID:        expiredOrd.ID,
		PaymentMethod:  "VA",
		Provider:       "XENDIT",
		ProviderRefID:  "xen-late",
		IdempotencyKey: "pmt-idem-late",
		AmountMinor:    50000,
	})
	if err != nil {
		t.Fatalf("late payment: %v", err)
	}
	if !lateRes.RefundCreated || !repo.lateRefundMade {
		t.Errorf("expected auto-refund created for late payment")
	}
}
