package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/pkg/auth"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/handler"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/middleware"
)

type mockOrderClient struct {
	getCalls int
	orders   map[string]*domain.OrderDTO
}

func (m *mockOrderClient) CreateOrder(_ context.Context, req domain.CreateOrderRequest) (*domain.OrderDTO, error) {
	o := &domain.OrderDTO{
		ID:              "ord-1",
		OrderNumber:     "ORD-20261227-0001",
		CustomerID:      req.CustomerID,
		CustomerEmail:   req.CustomerEmail,
		Status:          "PENDING_PAYMENT",
		GrandTotalMinor: 100000,
		Currency:        "IDR",
	}
	m.orders[o.ID] = o
	return o, nil
}

func (m *mockOrderClient) GetOrder(_ context.Context, id string) (*domain.OrderDTO, error) {
	m.getCalls++
	o, ok := m.orders[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return o, nil
}

func (m *mockOrderClient) ListOrders(_ context.Context, _ string, page, pageSize int32) (*domain.OrderListDTO, error) {
	return &domain.OrderListDTO{Page: page, PageSize: pageSize}, nil
}

func (m *mockOrderClient) UpdateOrderStatus(_ context.Context, id, status string) (*domain.OrderDTO, error) {
	o, ok := m.orders[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	o.Status = status
	return o, nil
}

func (m *mockOrderClient) CreateVoucher(_ context.Context, req domain.CreateVoucherRequest) (*domain.VoucherDTO, error) {
	return &domain.VoucherDTO{ID: "v-1", Code: req.Code, DiscountType: req.DiscountType, DiscountValue: req.DiscountValue, Quota: req.Quota}, nil
}

func (m *mockOrderClient) ProcessPayment(_ context.Context, orderID string, _ domain.ProcessPaymentRequest) (*domain.PaymentResultDTO, error) {
	return &domain.PaymentResultDTO{
		OrderID:       orderID,
		PaymentID:     "pmt-1",
		PaymentStatus: "PAID",
		OrderStatus:   "PAID",
		Message:       "payment confirmed",
	}, nil
}

type mockAuditClient struct {
	events []domain.AuditEventDTO
}

func (m *mockAuditClient) GetOrderAudit(_ context.Context, _ string) ([]domain.AuditEventDTO, error) {
	return m.events, nil
}

type mockCache struct {
	store       map[string]*domain.OrderDTO
	invalidated []string
}

func (c *mockCache) GetOrder(_ context.Context, id string) (*domain.OrderDTO, error) {
	return c.store[id], nil
}

func (c *mockCache) SetOrder(_ context.Context, order *domain.OrderDTO) error {
	c.store[order.ID] = order
	return nil
}

func (c *mockCache) InvalidateOrder(_ context.Context, id string) error {
	delete(c.store, id)
	c.invalidated = append(c.invalidated, id)
	return nil
}

func setupRouter(oc domain.OrderServiceClient, ac domain.AuditServiceClient, cache domain.OrderCache) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.RequestID())
	h := handler.NewOrderHandler(oc, ac, cache, zap.NewNop())
	h.RegisterRoutes(r.Group("/api/v1"))
	return r
}

func TestGetOrder_CacheAside(t *testing.T) {
	oc := &mockOrderClient{
		orders: map[string]*domain.OrderDTO{
			"ord-1": {ID: "ord-1", CustomerID: "c1", Status: "PENDING_PAYMENT", GrandTotalMinor: 50000, Currency: "IDR"},
		},
	}
	cache := &mockCache{store: make(map[string]*domain.OrderDTO)}
	r := setupRouter(oc, &mockAuditClient{}, cache)

	w1 := httptest.NewRecorder()
	req1, _ := http.NewRequest(http.MethodGet, "/api/v1/orders/ord-1", nil)
	r.ServeHTTP(w1, req1)

	if w1.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w1.Code)
	}
	var resp1 domain.APIResponse
	_ = json.Unmarshal(w1.Body.Bytes(), &resp1)
	if resp1.CacheHit == nil || *resp1.CacheHit {
		t.Errorf("expected cache_hit=false on first read")
	}

	w2 := httptest.NewRecorder()
	req2, _ := http.NewRequest(http.MethodGet, "/api/v1/orders/ord-1", nil)
	r.ServeHTTP(w2, req2)

	var resp2 domain.APIResponse
	_ = json.Unmarshal(w2.Body.Bytes(), &resp2)
	if resp2.CacheHit == nil || !*resp2.CacheHit {
		t.Errorf("expected cache_hit=true on second read")
	}
	if oc.getCalls != 1 {
		t.Errorf("expected grpc call count to stay 1, got %d", oc.getCalls)
	}
}

func TestProcessPayment_InvalidatesCache(t *testing.T) {
	oc := &mockOrderClient{
		orders: map[string]*domain.OrderDTO{
			"ord-1": {ID: "ord-1", Status: "PENDING_PAYMENT"},
		},
	}
	cache := &mockCache{store: map[string]*domain.OrderDTO{
		"ord-1": {ID: "ord-1", Status: "PENDING_PAYMENT"},
	}}
	r := setupRouter(oc, &mockAuditClient{}, cache)

	body := bytes.NewBufferString(`{"payment_method":"QRIS","provider":"MIDTRANS","idempotency_key":"pmt-1","amount_minor":50000}`)
	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodPost, "/api/v1/orders/ord-1/payments", body)
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	if len(cache.invalidated) != 1 || cache.invalidated[0] != "ord-1" {
		t.Errorf("expected ord-1 cache invalidation, got %v", cache.invalidated)
	}
}

func TestGetOrderSummary_ConcurrentFanOut(t *testing.T) {
	oc := &mockOrderClient{
		orders: map[string]*domain.OrderDTO{
			"ord-1": {ID: "ord-1", Status: "PAID", GrandTotalMinor: 250000, Currency: "IDR"},
		},
	}
	ac := &mockAuditClient{
		events: []domain.AuditEventDTO{
			{ID: "evt-1", OrderID: "ord-1", EventType: "ORDER_CREATED", Status: "PENDING_PAYMENT"},
			{ID: "evt-2", OrderID: "ord-1", EventType: "ORDER_PAID", Status: "PAID"},
		},
	}
	r := setupRouter(oc, ac, &mockCache{store: make(map[string]*domain.OrderDTO)})

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/orders/ord-1/summary", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var envelope struct {
		Success bool                   `json:"success"`
		Data    domain.OrderSummaryDTO `json:"data"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &envelope)
	if envelope.Data.Order == nil || envelope.Data.Order.ID != "ord-1" {
		t.Errorf("expected order ord-1 in summary")
	}
	if len(envelope.Data.AuditEvents) != 2 {
		t.Errorf("expected 2 audit events in summary, got %d", len(envelope.Data.AuditEvents))
	}
}

func TestGetOrder_IDORForbidden(t *testing.T) {
	oc := &mockOrderClient{
		orders: map[string]*domain.OrderDTO{
			"ord-1": {ID: "ord-1", CustomerID: "owner-user", Status: "PENDING_PAYMENT"},
		},
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(middleware.RequestID())
	r.Use(func(c *gin.Context) {
		middleware.SetAuthUser(c, &middleware.AuthUser{
			UserID: "other-user",
			Email:  "attacker@example.com",
			Role:   auth.RoleCustomer,
		})
		c.Next()
	})
	h := handler.NewOrderHandler(oc, &mockAuditClient{}, &mockCache{store: make(map[string]*domain.OrderDTO)}, zap.NewNop())
	h.RegisterRoutes(r.Group("/api/v1"))

	w := httptest.NewRecorder()
	req, _ := http.NewRequest(http.MethodGet, "/api/v1/orders/ord-1", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 Forbidden for cross-user order access, got %d", w.Code)
	}
}
