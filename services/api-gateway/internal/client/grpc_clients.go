package client

import (
	"context"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	auditv1 "github.com/portfolio/go-commerce-microservices/gen/proto/audit/v1"
	catalogv1 "github.com/portfolio/go-commerce-microservices/gen/proto/catalog/v1"
	orderv1 "github.com/portfolio/go-commerce-microservices/gen/proto/order/v1"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/middleware"
)

const (
	defaultRPCTimeout    = 5 * time.Second
	requestIDMetadataKey = "x-request-id"
)

// --- Catalog gRPC Client ---

type CatalogGRPCClient struct {
	client catalogv1.CatalogServiceClient
	conn   *grpc.ClientConn
}

func NewCatalogGRPCClient(addr string) (*CatalogGRPCClient, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create catalog grpc client %s: %w", addr, err)
	}
	return &CatalogGRPCClient{
		client: catalogv1.NewCatalogServiceClient(conn),
		conn:   conn,
	}, nil
}

func (c *CatalogGRPCClient) Close() error {
	return c.conn.Close()
}

func (c *CatalogGRPCClient) CreateCategory(ctx context.Context, req domain.CreateCategoryRequest) (*domain.CategoryDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.CreateCategory(rpcCtx, &catalogv1.CreateCategoryRequest{
		ParentId: req.ParentID,
		Name:     req.Name,
		Slug:     req.Slug,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	cat := resp.GetCategory()
	return &domain.CategoryDTO{
		ID:       cat.GetId(),
		ParentID: cat.GetParentId(),
		Name:     cat.GetName(),
		Slug:     cat.GetSlug(),
	}, nil
}

func (c *CatalogGRPCClient) CreateProduct(ctx context.Context, req domain.CreateProductRequest) (*domain.ProductDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	variants := make([]*catalogv1.VariantInput, 0, len(req.Variants))
	for _, v := range req.Variants {
		variants = append(variants, &catalogv1.VariantInput{
			Sku:            v.SKU,
			AttributesJson: v.AttributesJSON,
			PriceMinor:     v.PriceMinor,
			WeightGrams:    v.WeightGrams,
			InitialStock:   v.InitialStock,
		})
	}

	resp, err := c.client.CreateProduct(rpcCtx, &catalogv1.CreateProductRequest{
		CategoryId:  req.CategoryID,
		Name:        req.Name,
		Slug:        req.Slug,
		Description: req.Description,
		Variants:    variants,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return fromProtoProduct(resp.GetProduct()), nil
}

func (c *CatalogGRPCClient) GetProduct(ctx context.Context, id string) (*domain.ProductDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.GetProduct(rpcCtx, &catalogv1.GetProductRequest{Id: id})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return fromProtoProduct(resp.GetProduct()), nil
}

func (c *CatalogGRPCClient) ListProducts(ctx context.Context, categoryID, search string, page, pageSize int32) (*domain.ProductListDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.ListProducts(rpcCtx, &catalogv1.ListProductsRequest{
		CategoryId: categoryID,
		Search:     search,
		Page:       page,
		PageSize:   pageSize,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}

	products := make([]domain.ProductDTO, 0, len(resp.GetProducts()))
	for _, p := range resp.GetProducts() {
		products = append(products, *fromProtoProduct(p))
	}
	return &domain.ProductListDTO{
		Products: products,
		Total:    resp.GetTotal(),
		Page:     resp.GetPage(),
		PageSize: resp.GetPageSize(),
	}, nil
}

func (c *CatalogGRPCClient) RestockVariant(ctx context.Context, variantID string, quantity int32) (*domain.VariantDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.RestockVariant(rpcCtx, &catalogv1.RestockVariantRequest{
		VariantId: variantID,
		Quantity:  quantity,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return fromProtoVariant(resp.GetVariant()), nil
}

// --- Order gRPC Client ---

type OrderGRPCClient struct {
	client orderv1.OrderServiceClient
	conn   *grpc.ClientConn
}

func NewOrderGRPCClient(addr string) (*OrderGRPCClient, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create order grpc client %s: %w", addr, err)
	}
	return &OrderGRPCClient{
		client: orderv1.NewOrderServiceClient(conn),
		conn:   conn,
	}, nil
}

func (c *OrderGRPCClient) Close() error {
	return c.conn.Close()
}

func (c *OrderGRPCClient) CreateOrder(ctx context.Context, req domain.CreateOrderRequest) (*domain.OrderDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	items := make([]*orderv1.OrderItemInput, 0, len(req.Items))
	for _, it := range req.Items {
		items = append(items, &orderv1.OrderItemInput{
			VariantId: it.VariantID,
			Quantity:  it.Quantity,
		})
	}

	resp, err := c.client.CreateOrder(rpcCtx, &orderv1.CreateOrderRequest{
		CustomerId:     req.CustomerID,
		CustomerEmail:  req.CustomerEmail,
		IdempotencyKey: req.IdempotencyKey,
		VoucherCode:    req.VoucherCode,
		ShippingAddress: &orderv1.ShippingAddress{
			RecipientName: req.ShippingAddress.RecipientName,
			Phone:         req.ShippingAddress.Phone,
			Street:        req.ShippingAddress.Street,
			City:          req.ShippingAddress.City,
			Province:      req.ShippingAddress.Province,
			PostalCode:    req.ShippingAddress.PostalCode,
		},
		Items: items,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return fromProtoOrder(resp.GetOrder()), nil
}

func (c *OrderGRPCClient) GetOrder(ctx context.Context, id string) (*domain.OrderDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.GetOrder(rpcCtx, &orderv1.GetOrderRequest{Id: id})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return fromProtoOrder(resp.GetOrder()), nil
}

func (c *OrderGRPCClient) ListOrders(ctx context.Context, customerID string, page, pageSize int32) (*domain.OrderListDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.ListOrders(rpcCtx, &orderv1.ListOrdersRequest{
		CustomerId: customerID,
		Page:       page,
		PageSize:   pageSize,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}

	orders := make([]domain.OrderDTO, 0, len(resp.GetOrders()))
	for _, o := range resp.GetOrders() {
		orders = append(orders, *fromProtoOrder(o))
	}
	return &domain.OrderListDTO{
		Orders:   orders,
		Total:    resp.GetTotal(),
		Page:     resp.GetPage(),
		PageSize: resp.GetPageSize(),
	}, nil
}

func (c *OrderGRPCClient) UpdateOrderStatus(ctx context.Context, id, newStatus string) (*domain.OrderDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.UpdateOrderStatus(rpcCtx, &orderv1.UpdateOrderStatusRequest{
		Id:     id,
		Status: newStatus,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return fromProtoOrder(resp.GetOrder()), nil
}

func (c *OrderGRPCClient) CreateVoucher(ctx context.Context, req domain.CreateVoucherRequest) (*domain.VoucherDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.CreateVoucher(rpcCtx, &orderv1.CreateVoucherRequest{
		Code:             req.Code,
		DiscountType:     req.DiscountType,
		DiscountValue:    req.DiscountValue,
		MinPurchaseMinor: req.MinPurchaseMinor,
		MaxDiscountMinor: req.MaxDiscountMinor,
		Quota:            req.Quota,
		StartsAt:         req.StartsAt,
		ExpiresAt:        req.ExpiresAt,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return &domain.VoucherDTO{
		ID:               resp.GetId(),
		Code:             resp.GetCode(),
		DiscountType:     resp.GetDiscountType(),
		DiscountValue:    resp.GetDiscountValue(),
		MinPurchaseMinor: resp.GetMinPurchaseMinor(),
		MaxDiscountMinor: resp.GetMaxDiscountMinor(),
		Quota:            resp.GetQuota(),
		UsedCount:        resp.GetUsedCount(),
		StartsAt:         resp.GetStartsAt(),
		ExpiresAt:        resp.GetExpiresAt(),
	}, nil
}

func (c *OrderGRPCClient) ProcessPayment(ctx context.Context, orderID string, req domain.ProcessPaymentRequest) (*domain.PaymentResultDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.ProcessPayment(rpcCtx, &orderv1.ProcessPaymentRequest{
		OrderId:        orderID,
		PaymentMethod:  req.PaymentMethod,
		Provider:       req.Provider,
		ProviderRefId:  req.ProviderRefID,
		IdempotencyKey: req.IdempotencyKey,
		AmountMinor:    req.AmountMinor,
	})
	if err != nil {
		return nil, mapGRPCError(err)
	}
	return &domain.PaymentResultDTO{
		OrderID:       resp.GetOrderId(),
		PaymentID:     resp.GetPaymentId(),
		PaymentStatus: resp.GetPaymentStatus(),
		OrderStatus:   resp.GetOrderStatus(),
		RefundID:      resp.GetRefundId(),
		RefundCreated: resp.GetRefundCreated(),
		Message:       resp.GetMessage(),
	}, nil
}

// --- Audit gRPC Client ---

type AuditGRPCClient struct {
	client auditv1.AuditServiceClient
	conn   *grpc.ClientConn
}

func NewAuditGRPCClient(addr string) (*AuditGRPCClient, error) {
	conn, err := grpc.NewClient(addr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("create audit grpc client %s: %w", addr, err)
	}
	return &AuditGRPCClient{
		client: auditv1.NewAuditServiceClient(conn),
		conn:   conn,
	}, nil
}

func (c *AuditGRPCClient) Close() error {
	return c.conn.Close()
}

func (c *AuditGRPCClient) GetOrderAudit(ctx context.Context, orderID string) ([]domain.AuditEventDTO, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx, defaultRPCTimeout)
	defer cancel()

	resp, err := c.client.GetOrderAudit(rpcCtx, &auditv1.GetOrderAuditRequest{OrderId: orderID})
	if err != nil {
		return nil, mapGRPCError(err)
	}

	events := make([]domain.AuditEventDTO, 0, len(resp.GetEvents()))
	for _, e := range resp.GetEvents() {
		events = append(events, domain.AuditEventDTO{
			ID:        e.GetId(),
			OrderID:   e.GetOrderId(),
			EventType: e.GetEventType(),
			Status:    e.GetStatus(),
			Message:   e.GetMessage(),
			RequestID: e.GetRequestId(),
			CreatedAt: e.GetCreatedAt(),
		})
	}
	return events, nil
}

func withMetadataAndTimeout(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	reqID := middleware.RequestIDFromContext(ctx)
	if reqID != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, requestIDMetadataKey, reqID)
	}
	return context.WithTimeout(ctx, timeout)
}

func fromProtoProduct(p *catalogv1.Product) *domain.ProductDTO {
	if p == nil {
		return nil
	}
	variants := make([]domain.VariantDTO, 0, len(p.GetVariants()))
	for _, v := range p.GetVariants() {
		variants = append(variants, *fromProtoVariant(v))
	}
	return &domain.ProductDTO{
		ID:          p.GetId(),
		CategoryID:  p.GetCategoryId(),
		Name:        p.GetName(),
		Slug:        p.GetSlug(),
		Description: p.GetDescription(),
		Status:      p.GetStatus(),
		Variants:    variants,
		CreatedAt:   p.GetCreatedAt(),
	}
}

func fromProtoVariant(v *catalogv1.Variant) *domain.VariantDTO {
	if v == nil {
		return nil
	}
	return &domain.VariantDTO{
		ID:             v.GetId(),
		ProductID:      v.GetProductId(),
		ProductName:    v.GetProductName(),
		SKU:            v.GetSku(),
		AttributesJSON: v.GetAttributesJson(),
		PriceMinor:     v.GetPriceMinor(),
		WeightGrams:    v.GetWeightGrams(),
		AvailableQty:   v.GetAvailableQty(),
		ReservedQty:    v.GetReservedQty(),
		IsActive:       v.GetIsActive(),
	}
}

func fromProtoOrder(o *orderv1.Order) *domain.OrderDTO {
	if o == nil {
		return nil
	}
	items := make([]domain.OrderItemDTO, 0, len(o.GetItems()))
	for _, it := range o.GetItems() {
		items = append(items, domain.OrderItemDTO{
			VariantID:      it.GetVariantId(),
			ProductName:    it.GetProductName(),
			SKU:            it.GetSku(),
			UnitPriceMinor: it.GetUnitPriceMinor(),
			Quantity:       it.GetQuantity(),
			SubtotalMinor:  it.GetSubtotalMinor(),
		})
	}
	var addr domain.ShippingAddressDTO
	if a := o.GetShippingAddress(); a != nil {
		addr = domain.ShippingAddressDTO{
			RecipientName: a.GetRecipientName(),
			Phone:         a.GetPhone(),
			Street:        a.GetStreet(),
			City:          a.GetCity(),
			Province:      a.GetProvince(),
			PostalCode:    a.GetPostalCode(),
		}
	}
	return &domain.OrderDTO{
		ID:               o.GetId(),
		OrderNumber:      o.GetOrderNumber(),
		CustomerID:       o.GetCustomerId(),
		CustomerEmail:    o.GetCustomerEmail(),
		Status:           o.GetStatus(),
		SubtotalMinor:    o.GetSubtotalMinor(),
		DiscountMinor:    o.GetDiscountMinor(),
		ShippingFeeMinor: o.GetShippingFeeMinor(),
		TaxMinor:         o.GetTaxMinor(),
		GrandTotalMinor:  o.GetGrandTotalMinor(),
		Currency:         o.GetCurrency(),
		VoucherCode:      o.GetVoucherCode(),
		ShippingAddress:  addr,
		Items:            items,
		ExpiresAt:        o.GetExpiresAt(),
		CreatedAt:        o.GetCreatedAt(),
		UpdatedAt:        o.GetUpdatedAt(),
	}
}

func mapGRPCError(err error) error {
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	switch st.Code() {
	case codes.NotFound:
		return fmt.Errorf("%w: %s", domain.ErrNotFound, st.Message())
	case codes.InvalidArgument:
		return fmt.Errorf("%w: %s", domain.ErrInvalidInput, st.Message())
	case codes.FailedPrecondition, codes.ResourceExhausted, codes.AlreadyExists:
		return fmt.Errorf("%w: %s", domain.ErrConflict, st.Message())
	case codes.Unavailable, codes.DeadlineExceeded:
		return fmt.Errorf("%w: %s", domain.ErrUpstreamUnavailable, st.Message())
	default:
		return fmt.Errorf("upstream error (%s): %s", st.Code(), st.Message())
	}
}
