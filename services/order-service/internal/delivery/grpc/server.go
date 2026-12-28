package grpcdelivery

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	orderv1 "github.com/portfolio/go-commerce-microservices/gen/proto/order/v1"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/usecase"
)

type OrderGRPCServer struct {
	orderv1.UnimplementedOrderServiceServer
	uc *usecase.OrderUsecase
}

func NewOrderGRPCServer(uc *usecase.OrderUsecase) *OrderGRPCServer {
	return &OrderGRPCServer{uc: uc}
}

func (s *OrderGRPCServer) CreateOrder(ctx context.Context, req *orderv1.CreateOrderRequest) (*orderv1.CreateOrderResponse, error) {
	items := make([]usecase.CreateOrderItemInput, 0, len(req.GetItems()))
	for _, it := range req.GetItems() {
		items = append(items, usecase.CreateOrderItemInput{
			VariantID: it.GetVariantId(),
			Quantity:  it.GetQuantity(),
		})
	}

	var addr domain.ShippingAddress
	if a := req.GetShippingAddress(); a != nil {
		addr = domain.ShippingAddress{
			RecipientName: a.GetRecipientName(),
			Phone:         a.GetPhone(),
			Street:        a.GetStreet(),
			City:          a.GetCity(),
			Province:      a.GetProvince(),
			PostalCode:    a.GetPostalCode(),
		}
	}

	order, err := s.uc.CreateOrder(ctx, usecase.CreateOrderInput{
		CustomerID:      req.GetCustomerId(),
		CustomerEmail:   req.GetCustomerEmail(),
		IdempotencyKey:  req.GetIdempotencyKey(),
		VoucherCode:     req.GetVoucherCode(),
		ShippingAddress: addr,
		Items:           items,
	})
	if err != nil {
		return nil, mapDomainError(err)
	}
	return &orderv1.CreateOrderResponse{Order: toProtoOrder(order)}, nil
}

func (s *OrderGRPCServer) GetOrder(ctx context.Context, req *orderv1.GetOrderRequest) (*orderv1.GetOrderResponse, error) {
	order, err := s.uc.GetOrder(ctx, req.GetId())
	if err != nil {
		return nil, mapDomainError(err)
	}
	return &orderv1.GetOrderResponse{Order: toProtoOrder(order)}, nil
}

func (s *OrderGRPCServer) ListOrders(ctx context.Context, req *orderv1.ListOrdersRequest) (*orderv1.ListOrdersResponse, error) {
	res, err := s.uc.ListOrders(ctx, domain.ListFilter{
		CustomerID: req.GetCustomerId(),
		Page:       req.GetPage(),
		PageSize:   req.GetPageSize(),
	})
	if err != nil {
		return nil, mapDomainError(err)
	}

	orders := make([]*orderv1.Order, 0, len(res.Orders))
	for i := range res.Orders {
		orders = append(orders, toProtoOrder(&res.Orders[i]))
	}
	return &orderv1.ListOrdersResponse{
		Orders:   orders,
		Total:    res.Total,
		Page:     res.Page,
		PageSize: res.PageSize,
	}, nil
}

func (s *OrderGRPCServer) UpdateOrderStatus(ctx context.Context, req *orderv1.UpdateOrderStatusRequest) (*orderv1.UpdateOrderStatusResponse, error) {
	order, err := s.uc.UpdateOrderStatus(ctx, req.GetId(), domain.OrderStatus(req.GetStatus()))
	if err != nil {
		return nil, mapDomainError(err)
	}
	return &orderv1.UpdateOrderStatusResponse{Order: toProtoOrder(order)}, nil
}

func (s *OrderGRPCServer) CreateVoucher(ctx context.Context, req *orderv1.CreateVoucherRequest) (*orderv1.CreateVoucherResponse, error) {
	startsAt, err := parseRFC3339OrDefault(req.GetStartsAt(), time.Now().UTC())
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid starts_at timestamp")
	}
	expiresAt, err := parseRFC3339OrDefault(req.GetExpiresAt(), startsAt.Add(30*24*time.Hour))
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "invalid expires_at timestamp")
	}

	v, err := s.uc.CreateVoucher(ctx, usecase.CreateVoucherInput{
		Code:             req.GetCode(),
		DiscountType:     req.GetDiscountType(),
		DiscountValue:    req.GetDiscountValue(),
		MinPurchaseMinor: req.GetMinPurchaseMinor(),
		MaxDiscountMinor: req.GetMaxDiscountMinor(),
		Quota:            req.GetQuota(),
		StartsAt:         startsAt,
		ExpiresAt:        expiresAt,
	})
	if err != nil {
		return nil, mapDomainError(err)
	}
	return &orderv1.CreateVoucherResponse{
		Id:               v.ID,
		Code:             v.Code,
		DiscountType:     v.DiscountType,
		DiscountValue:    v.DiscountValue,
		MinPurchaseMinor: v.MinPurchaseMinor,
		MaxDiscountMinor: v.MaxDiscountMinor,
		Quota:            v.Quota,
		UsedCount:        v.UsedCount,
		StartsAt:         v.StartsAt.UTC().Format(time.RFC3339),
		ExpiresAt:        v.ExpiresAt.UTC().Format(time.RFC3339),
	}, nil
}

func (s *OrderGRPCServer) ProcessPayment(ctx context.Context, req *orderv1.ProcessPaymentRequest) (*orderv1.ProcessPaymentResponse, error) {
	res, err := s.uc.ProcessPayment(ctx, domain.PaymentInput{
		OrderID:        req.GetOrderId(),
		PaymentMethod:  req.GetPaymentMethod(),
		Provider:       req.GetProvider(),
		ProviderRefID:  req.GetProviderRefId(),
		IdempotencyKey: req.GetIdempotencyKey(),
		AmountMinor:    req.GetAmountMinor(),
		RequestID:      usecase.RequestIDFromContext(ctx),
	})
	if err != nil {
		return nil, mapDomainError(err)
	}
	return &orderv1.ProcessPaymentResponse{
		OrderId:       res.OrderID,
		PaymentId:     res.PaymentID,
		PaymentStatus: res.PaymentStatus,
		OrderStatus:   string(res.OrderStatus),
		RefundId:      res.RefundID,
		RefundCreated: res.RefundCreated,
		Message:       res.Message,
	}, nil
}

func toProtoOrder(order *domain.Order) *orderv1.Order {
	items := make([]*orderv1.OrderItem, 0, len(order.Items))
	for _, it := range order.Items {
		items = append(items, &orderv1.OrderItem{
			VariantId:      it.VariantID,
			ProductName:    it.ProductNameSnapshot,
			Sku:            it.SKUSnapshot,
			UnitPriceMinor: it.UnitPriceMinor,
			Quantity:       it.Quantity,
			SubtotalMinor:  it.SubtotalMinor,
		})
	}
	return &orderv1.Order{
		Id:               order.ID,
		OrderNumber:      order.OrderNumber,
		CustomerId:       order.CustomerID,
		CustomerEmail:    order.CustomerEmail,
		Status:           string(order.Status),
		SubtotalMinor:    order.SubtotalMinor,
		DiscountMinor:    order.DiscountMinor,
		ShippingFeeMinor: order.ShippingFeeMinor,
		TaxMinor:         order.TaxMinor,
		GrandTotalMinor:  order.GrandTotalMinor,
		Currency:         order.Currency,
		VoucherCode:      order.VoucherCode,
		ShippingAddress: &orderv1.ShippingAddress{
			RecipientName: order.ShippingAddress.RecipientName,
			Phone:         order.ShippingAddress.Phone,
			Street:        order.ShippingAddress.Street,
			City:          order.ShippingAddress.City,
			Province:      order.ShippingAddress.Province,
			PostalCode:    order.ShippingAddress.PostalCode,
		},
		Items:     items,
		ExpiresAt: order.ExpiresAt.UTC().Format(time.RFC3339),
		CreatedAt: order.CreatedAt.UTC().Format(time.RFC3339),
		UpdatedAt: order.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

func parseRFC3339OrDefault(raw string, fallback time.Time) (time.Time, error) {
	if raw == "" {
		return fallback, nil
	}
	return time.Parse(time.RFC3339, raw)
}

func mapDomainError(err error) error {
	switch {
	case errors.Is(err, domain.ErrOrderNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, domain.ErrInvalidOrder), errors.Is(err, domain.ErrVoucherInvalid), errors.Is(err, domain.ErrPaymentAmountMismatch):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrInsufficientStock):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, domain.ErrInvalidStatusTransition):
		return status.Error(codes.FailedPrecondition, err.Error())
	default:
		return status.Error(codes.Internal, "internal server error")
	}
}
