package grpcdelivery

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	catalogv1 "github.com/portfolio/go-commerce-microservices/gen/proto/catalog/v1"
	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/usecase"
)

// CatalogGRPCServer exposes CatalogUsecase operations over gRPC.
type CatalogGRPCServer struct {
	catalogv1.UnimplementedCatalogServiceServer
	uc *usecase.CatalogUsecase
}

func NewCatalogGRPCServer(uc *usecase.CatalogUsecase) *CatalogGRPCServer {
	return &CatalogGRPCServer{uc: uc}
}

func (s *CatalogGRPCServer) CreateCategory(ctx context.Context, req *catalogv1.CreateCategoryRequest) (*catalogv1.CreateCategoryResponse, error) {
	cat, err := s.uc.CreateCategory(ctx, req.GetParentId(), req.GetName(), req.GetSlug())
	if err != nil {
		return nil, mapError(err)
	}
	return &catalogv1.CreateCategoryResponse{
		Category: &catalogv1.Category{
			Id:       cat.ID,
			ParentId: cat.ParentID,
			Name:     cat.Name,
			Slug:     cat.Slug,
		},
	}, nil
}

func (s *CatalogGRPCServer) CreateProduct(ctx context.Context, req *catalogv1.CreateProductRequest) (*catalogv1.CreateProductResponse, error) {
	variants := make([]domain.VariantInput, 0, len(req.GetVariants()))
	for _, v := range req.GetVariants() {
		variants = append(variants, domain.VariantInput{
			SKU:            v.GetSku(),
			AttributesJSON: v.GetAttributesJson(),
			PriceMinor:     v.GetPriceMinor(),
			WeightGrams:    v.GetWeightGrams(),
			InitialStock:   v.GetInitialStock(),
		})
	}

	prod, err := s.uc.CreateProduct(ctx, usecase.CreateProductInput{
		CategoryID:  req.GetCategoryId(),
		Name:        req.GetName(),
		Slug:        req.GetSlug(),
		Description: req.GetDescription(),
		Variants:    variants,
	})
	if err != nil {
		return nil, mapError(err)
	}
	return &catalogv1.CreateProductResponse{Product: toProtoProduct(prod)}, nil
}

func (s *CatalogGRPCServer) GetProduct(ctx context.Context, req *catalogv1.GetProductRequest) (*catalogv1.GetProductResponse, error) {
	prod, err := s.uc.GetProduct(ctx, req.GetId())
	if err != nil {
		return nil, mapError(err)
	}
	return &catalogv1.GetProductResponse{Product: toProtoProduct(prod)}, nil
}

func (s *CatalogGRPCServer) ListProducts(ctx context.Context, req *catalogv1.ListProductsRequest) (*catalogv1.ListProductsResponse, error) {
	res, err := s.uc.ListProducts(ctx, domain.ListProductsFilter{
		CategoryID: req.GetCategoryId(),
		Search:     req.GetSearch(),
		Page:       req.GetPage(),
		PageSize:   req.GetPageSize(),
	})
	if err != nil {
		return nil, mapError(err)
	}

	products := make([]*catalogv1.Product, 0, len(res.Products))
	for i := range res.Products {
		products = append(products, toProtoProduct(&res.Products[i]))
	}
	return &catalogv1.ListProductsResponse{
		Products: products,
		Total:    res.Total,
		Page:     res.Page,
		PageSize: res.PageSize,
	}, nil
}

func (s *CatalogGRPCServer) GetVariantsByIDs(ctx context.Context, req *catalogv1.GetVariantsByIDsRequest) (*catalogv1.GetVariantsByIDsResponse, error) {
	variants, err := s.uc.GetVariantsByIDs(ctx, req.GetVariantIds())
	if err != nil {
		return nil, mapError(err)
	}
	out := make([]*catalogv1.Variant, 0, len(variants))
	for i := range variants {
		out = append(out, toProtoVariant(&variants[i]))
	}
	return &catalogv1.GetVariantsByIDsResponse{Variants: out}, nil
}

func (s *CatalogGRPCServer) RestockVariant(ctx context.Context, req *catalogv1.RestockVariantRequest) (*catalogv1.RestockVariantResponse, error) {
	v, err := s.uc.RestockVariant(ctx, req.GetVariantId(), req.GetQuantity())
	if err != nil {
		return nil, mapError(err)
	}
	return &catalogv1.RestockVariantResponse{Variant: toProtoVariant(v)}, nil
}

func (s *CatalogGRPCServer) ReserveStock(ctx context.Context, req *catalogv1.ReserveStockRequest) (*catalogv1.ReserveStockResponse, error) {
	items := toDomainStockItems(req.GetItems())
	if err := s.uc.ReserveStock(ctx, req.GetOrderId(), items); err != nil {
		return nil, mapError(err)
	}
	return &catalogv1.ReserveStockResponse{Success: true}, nil
}

func (s *CatalogGRPCServer) ReleaseStock(ctx context.Context, req *catalogv1.ReleaseStockRequest) (*catalogv1.ReleaseStockResponse, error) {
	items := toDomainStockItems(req.GetItems())
	if err := s.uc.ReleaseStock(ctx, req.GetOrderId(), items); err != nil {
		return nil, mapError(err)
	}
	return &catalogv1.ReleaseStockResponse{Success: true}, nil
}

func (s *CatalogGRPCServer) CommitStock(ctx context.Context, req *catalogv1.CommitStockRequest) (*catalogv1.CommitStockResponse, error) {
	items := toDomainStockItems(req.GetItems())
	if err := s.uc.CommitStock(ctx, req.GetOrderId(), items); err != nil {
		return nil, mapError(err)
	}
	return &catalogv1.CommitStockResponse{Success: true}, nil
}

func toDomainStockItems(items []*catalogv1.StockItem) []domain.StockItem {
	out := make([]domain.StockItem, 0, len(items))
	for _, it := range items {
		out = append(out, domain.StockItem{
			VariantID: it.GetVariantId(),
			Quantity:  it.GetQuantity(),
		})
	}
	return out
}

func toProtoProduct(p *domain.Product) *catalogv1.Product {
	variants := make([]*catalogv1.Variant, 0, len(p.Variants))
	for i := range p.Variants {
		variants = append(variants, toProtoVariant(&p.Variants[i]))
	}
	return &catalogv1.Product{
		Id:          p.ID,
		CategoryId:  p.CategoryID,
		Name:        p.Name,
		Slug:        p.Slug,
		Description: p.Description,
		Status:      p.Status,
		Variants:    variants,
		CreatedAt:   p.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func toProtoVariant(v *domain.ProductVariant) *catalogv1.Variant {
	return &catalogv1.Variant{
		Id:             v.ID,
		ProductId:      v.ProductID,
		ProductName:    v.ProductName,
		Sku:            v.SKU,
		AttributesJson: v.AttributesJSON,
		PriceMinor:     v.PriceMinor,
		WeightGrams:    v.WeightGrams,
		AvailableQty:   v.AvailableQty,
		ReservedQty:    v.ReservedQty,
		IsActive:       v.IsActive,
	}
}

func mapError(err error) error {
	switch {
	case errors.Is(err, domain.ErrCategoryNotFound), errors.Is(err, domain.ErrProductNotFound), errors.Is(err, domain.ErrVariantNotFound):
		return status.Error(codes.NotFound, err.Error())
	case errors.Is(err, domain.ErrInvalidInput):
		return status.Error(codes.InvalidArgument, err.Error())
	case errors.Is(err, domain.ErrInsufficientStock):
		return status.Error(codes.ResourceExhausted, err.Error())
	case errors.Is(err, domain.ErrDuplicateSKU):
		return status.Error(codes.AlreadyExists, err.Error())
	default:
		return status.Error(codes.Internal, "internal server error")
	}
}
