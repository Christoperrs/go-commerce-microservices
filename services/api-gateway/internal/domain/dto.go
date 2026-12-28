package domain

import (
	"context"
	"errors"
)

var (
	ErrNotFound            = errors.New("resource not found")
	ErrInvalidInput        = errors.New("invalid input")
	ErrConflict            = errors.New("state conflict")
	ErrUpstreamUnavailable = errors.New("upstream service unavailable")
)

// --- Catalog DTOs ---

type CreateCategoryRequest struct {
	ParentID string `json:"parent_id"`
	Name     string `json:"name" binding:"required"`
	Slug     string `json:"slug"`
}

type CategoryDTO struct {
	ID       string `json:"id"`
	ParentID string `json:"parent_id,omitempty"`
	Name     string `json:"name"`
	Slug     string `json:"slug"`
}

type VariantInputDTO struct {
	SKU            string `json:"sku" binding:"required"`
	AttributesJSON string `json:"attributes_json"`
	PriceMinor     int64  `json:"price_minor" binding:"gte=0"`
	WeightGrams    int32  `json:"weight_grams" binding:"gte=0"`
	InitialStock   int32  `json:"initial_stock" binding:"gte=0"`
}

type CreateProductRequest struct {
	CategoryID  string            `json:"category_id" binding:"required"`
	Name        string            `json:"name" binding:"required"`
	Slug        string            `json:"slug"`
	Description string            `json:"description"`
	Variants    []VariantInputDTO `json:"variants" binding:"required,min=1,dive"`
}

type VariantDTO struct {
	ID             string `json:"id"`
	ProductID      string `json:"product_id"`
	ProductName    string `json:"product_name,omitempty"`
	SKU            string `json:"sku"`
	AttributesJSON string `json:"attributes_json"`
	PriceMinor     int64  `json:"price_minor"`
	WeightGrams    int32  `json:"weight_grams"`
	AvailableQty   int32  `json:"available_qty"`
	ReservedQty    int32  `json:"reserved_qty"`
	IsActive       bool   `json:"is_active"`
}

type ProductDTO struct {
	ID          string       `json:"id"`
	CategoryID  string       `json:"category_id"`
	Name        string       `json:"name"`
	Slug        string       `json:"slug"`
	Description string       `json:"description"`
	Status      string       `json:"status"`
	Variants    []VariantDTO `json:"variants"`
	CreatedAt   string       `json:"created_at"`
}

type ProductListDTO struct {
	Products []ProductDTO `json:"products"`
	Total    int64        `json:"total"`
	Page     int32        `json:"page"`
	PageSize int32        `json:"page_size"`
}

type RestockRequest struct {
	Quantity int32 `json:"quantity" binding:"required,gt=0"`
}

// --- Order, Voucher & Payment DTOs ---

type ShippingAddressDTO struct {
	RecipientName string `json:"recipient_name"`
	Phone         string `json:"phone"`
	Street        string `json:"street"`
	City          string `json:"city"`
	Province      string `json:"province"`
	PostalCode    string `json:"postal_code"`
}

type OrderItemRequest struct {
	VariantID string `json:"variant_id" binding:"required"`
	Quantity  int32  `json:"quantity" binding:"required,gt=0"`
}

type CreateOrderRequest struct {
	CustomerID      string             `json:"customer_id"`
	CustomerEmail   string             `json:"customer_email"`
	IdempotencyKey  string             `json:"idempotency_key"`
	VoucherCode     string             `json:"voucher_code"`
	ShippingAddress ShippingAddressDTO `json:"shipping_address"`
	Items           []OrderItemRequest `json:"items" binding:"required,min=1,dive"`
}

type UpdateOrderStatusRequest struct {
	Status string `json:"status" binding:"required,oneof=PENDING_PAYMENT PAID SHIPPED DELIVERED CANCELLED EXPIRED"`
}

type OrderItemDTO struct {
	VariantID      string `json:"variant_id"`
	ProductName    string `json:"product_name"`
	SKU            string `json:"sku"`
	UnitPriceMinor int64  `json:"unit_price_minor"`
	Quantity       int32  `json:"quantity"`
	SubtotalMinor  int64  `json:"subtotal_minor"`
}

type OrderDTO struct {
	ID               string             `json:"id"`
	OrderNumber      string             `json:"order_number"`
	CustomerID       string             `json:"customer_id"`
	CustomerEmail    string             `json:"customer_email"`
	Status           string             `json:"status"`
	SubtotalMinor    int64              `json:"subtotal_minor"`
	DiscountMinor    int64              `json:"discount_minor"`
	ShippingFeeMinor int64              `json:"shipping_fee_minor"`
	TaxMinor         int64              `json:"tax_minor"`
	GrandTotalMinor  int64              `json:"grand_total_minor"`
	Currency         string             `json:"currency"`
	VoucherCode      string             `json:"voucher_code,omitempty"`
	ShippingAddress  ShippingAddressDTO `json:"shipping_address"`
	Items            []OrderItemDTO     `json:"items"`
	ExpiresAt        string             `json:"expires_at"`
	CreatedAt        string             `json:"created_at"`
	UpdatedAt        string             `json:"updated_at"`
}

type OrderListDTO struct {
	Orders   []OrderDTO `json:"orders"`
	Total    int64      `json:"total"`
	Page     int32      `json:"page"`
	PageSize int32      `json:"page_size"`
}

type CreateVoucherRequest struct {
	Code             string `json:"code" binding:"required"`
	DiscountType     string `json:"discount_type" binding:"required,oneof=PERCENT FIXED"`
	DiscountValue    int64  `json:"discount_value" binding:"required,gt=0"`
	MinPurchaseMinor int64  `json:"min_purchase_minor" binding:"gte=0"`
	MaxDiscountMinor int64  `json:"max_discount_minor" binding:"gte=0"`
	Quota            int32  `json:"quota" binding:"required,gt=0"`
	StartsAt         string `json:"starts_at"`
	ExpiresAt        string `json:"expires_at"`
}

type VoucherDTO struct {
	ID               string `json:"id"`
	Code             string `json:"code"`
	DiscountType     string `json:"discount_type"`
	DiscountValue    int64  `json:"discount_value"`
	MinPurchaseMinor int64  `json:"min_purchase_minor"`
	MaxDiscountMinor int64  `json:"max_discount_minor"`
	Quota            int32  `json:"quota"`
	UsedCount        int32  `json:"used_count"`
	StartsAt         string `json:"starts_at"`
	ExpiresAt        string `json:"expires_at"`
}

type ProcessPaymentRequest struct {
	PaymentMethod  string `json:"payment_method" binding:"required"`
	Provider       string `json:"provider" binding:"required"`
	ProviderRefID  string `json:"provider_ref_id"`
	IdempotencyKey string `json:"idempotency_key" binding:"required"`
	AmountMinor    int64  `json:"amount_minor" binding:"required,gt=0"`
}

type PaymentResultDTO struct {
	OrderID       string `json:"order_id"`
	PaymentID     string `json:"payment_id"`
	PaymentStatus string `json:"payment_status"`
	OrderStatus   string `json:"order_status"`
	RefundID      string `json:"refund_id,omitempty"`
	RefundCreated bool   `json:"refund_created"`
	Message       string `json:"message"`
}

type AuditEventDTO struct {
	ID        string `json:"id"`
	OrderID   string `json:"order_id"`
	EventType string `json:"event_type"`
	Status    string `json:"status"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
	CreatedAt string `json:"created_at"`
}

type OrderSummaryDTO struct {
	Order       *OrderDTO       `json:"order"`
	AuditEvents []AuditEventDTO `json:"audit_events"`
}

type APIResponse struct {
	Success   bool   `json:"success"`
	Data      any    `json:"data,omitempty"`
	Error     string `json:"error,omitempty"`
	RequestID string `json:"request_id,omitempty"`
	CacheHit  *bool  `json:"cache_hit,omitempty"`
}

// --- Client & Cache Interfaces ---

type CatalogServiceClient interface {
	CreateCategory(ctx context.Context, req CreateCategoryRequest) (*CategoryDTO, error)
	CreateProduct(ctx context.Context, req CreateProductRequest) (*ProductDTO, error)
	GetProduct(ctx context.Context, id string) (*ProductDTO, error)
	ListProducts(ctx context.Context, categoryID, search string, page, pageSize int32) (*ProductListDTO, error)
	RestockVariant(ctx context.Context, variantID string, quantity int32) (*VariantDTO, error)
}

type OrderServiceClient interface {
	CreateOrder(ctx context.Context, req CreateOrderRequest) (*OrderDTO, error)
	GetOrder(ctx context.Context, id string) (*OrderDTO, error)
	ListOrders(ctx context.Context, customerID string, page, pageSize int32) (*OrderListDTO, error)
	UpdateOrderStatus(ctx context.Context, id, status string) (*OrderDTO, error)
	CreateVoucher(ctx context.Context, req CreateVoucherRequest) (*VoucherDTO, error)
	ProcessPayment(ctx context.Context, orderID string, req ProcessPaymentRequest) (*PaymentResultDTO, error)
}

type AuditServiceClient interface {
	GetOrderAudit(ctx context.Context, orderID string) ([]AuditEventDTO, error)
}

type OrderCache interface {
	GetOrder(ctx context.Context, id string) (*OrderDTO, error)
	SetOrder(ctx context.Context, order *OrderDTO) error
	InvalidateOrder(ctx context.Context, id string) error
}
