package usecase_test

import (
	"context"
	"errors"
	"testing"

	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/usecase"
)

type fakeCatalogRepo struct {
	categories map[string]*domain.Category
	products   map[string]*domain.Product
	variants   map[string]*domain.ProductVariant
}

func newFakeCatalogRepo() *fakeCatalogRepo {
	return &fakeCatalogRepo{
		categories: make(map[string]*domain.Category),
		products:   make(map[string]*domain.Product),
		variants:   make(map[string]*domain.ProductVariant),
	}
}

func (f *fakeCatalogRepo) CreateCategory(_ context.Context, cat *domain.Category) error {
	f.categories[cat.ID] = cat
	return nil
}

func (f *fakeCatalogRepo) CreateProduct(_ context.Context, p *domain.Product, initial map[string]int32) error {
	f.products[p.ID] = p
	for i := range p.Variants {
		v := p.Variants[i]
		v.AvailableQty = initial[v.ID]
		f.variants[v.ID] = &v
	}
	return nil
}

func (f *fakeCatalogRepo) GetProductByID(_ context.Context, id string) (*domain.Product, error) {
	p, ok := f.products[id]
	if !ok {
		return nil, domain.ErrProductNotFound
	}
	return p, nil
}

func (f *fakeCatalogRepo) ListProducts(_ context.Context, filter domain.ListProductsFilter) (*domain.ListProductsResult, error) {
	return &domain.ListProductsResult{Page: filter.Page, PageSize: filter.PageSize}, nil
}

func (f *fakeCatalogRepo) GetVariantsByIDs(_ context.Context, ids []string) ([]domain.ProductVariant, error) {
	out := make([]domain.ProductVariant, 0, len(ids))
	for _, id := range ids {
		if v, ok := f.variants[id]; ok {
			out = append(out, *v)
		}
	}
	return out, nil
}

func (f *fakeCatalogRepo) RestockVariant(_ context.Context, variantID string, qty int32) (*domain.ProductVariant, error) {
	v, ok := f.variants[variantID]
	if !ok {
		return nil, domain.ErrVariantNotFound
	}
	v.AvailableQty += qty
	return v, nil
}

func (f *fakeCatalogRepo) ReserveStock(_ context.Context, _ string, items []domain.StockItem) error {
	for _, it := range items {
		v, ok := f.variants[it.VariantID]
		if !ok || v.AvailableQty < it.Quantity {
			return domain.ErrInsufficientStock
		}
	}
	for _, it := range items {
		v := f.variants[it.VariantID]
		v.AvailableQty -= it.Quantity
		v.ReservedQty += it.Quantity
	}
	return nil
}

func (f *fakeCatalogRepo) ReleaseStock(_ context.Context, _ string, items []domain.StockItem) error {
	for _, it := range items {
		v, ok := f.variants[it.VariantID]
		if !ok || v.ReservedQty < it.Quantity {
			return domain.ErrInsufficientStock
		}
		v.AvailableQty += it.Quantity
		v.ReservedQty -= it.Quantity
	}
	return nil
}

func (f *fakeCatalogRepo) CommitStock(_ context.Context, _ string, items []domain.StockItem) error {
	for _, it := range items {
		v, ok := f.variants[it.VariantID]
		if !ok || v.ReservedQty < it.Quantity {
			return domain.ErrInsufficientStock
		}
		v.ReservedQty -= it.Quantity
	}
	return nil
}

func TestCatalogUsecase_ReserveReleaseCommit(t *testing.T) {
	repo := newFakeCatalogRepo()
	uc := usecase.NewCatalogUsecase(repo)
	ctx := context.Background()

	cat, err := uc.CreateCategory(ctx, "", "Electronics", "electronics")
	if err != nil {
		t.Fatalf("create category: %v", err)
	}

	prod, err := uc.CreateProduct(ctx, usecase.CreateProductInput{
		CategoryID:  cat.ID,
		Name:        "Mechanical Keyboard",
		Description: "Hot-swappable 75% keyboard",
		Variants: []domain.VariantInput{
			{SKU: "KB-BLK-RED", AttributesJSON: `{"color":"black","switch":"red"}`, PriceMinor: 850000, WeightGrams: 950, InitialStock: 5},
		},
	})
	if err != nil {
		t.Fatalf("create product: %v", err)
	}
	vid := prod.Variants[0].ID

	// Duplicate variant items are merged (2 + 1 = 3)
	if err := uc.ReserveStock(ctx, "ord-1", []domain.StockItem{
		{VariantID: vid, Quantity: 2},
		{VariantID: vid, Quantity: 1},
	}); err != nil {
		t.Fatalf("reserve stock: %v", err)
	}
	if repo.variants[vid].AvailableQty != 2 || repo.variants[vid].ReservedQty != 3 {
		t.Fatalf("expected avail=2 reserved=3, got avail=%d reserved=%d", repo.variants[vid].AvailableQty, repo.variants[vid].ReservedQty)
	}

	// Oversell prevented
	if err := uc.ReserveStock(ctx, "ord-2", []domain.StockItem{{VariantID: vid, Quantity: 3}}); !errors.Is(err, domain.ErrInsufficientStock) {
		t.Fatalf("expected ErrInsufficientStock, got %v", err)
	}

	// Release 1 back to available
	if err := uc.ReleaseStock(ctx, "ord-1", []domain.StockItem{{VariantID: vid, Quantity: 1}}); err != nil {
		t.Fatalf("release stock: %v", err)
	}
	if repo.variants[vid].AvailableQty != 3 || repo.variants[vid].ReservedQty != 2 {
		t.Fatalf("expected avail=3 reserved=2, got avail=%d reserved=%d", repo.variants[vid].AvailableQty, repo.variants[vid].ReservedQty)
	}

	// Commit remaining 2
	if err := uc.CommitStock(ctx, "ord-1", []domain.StockItem{{VariantID: vid, Quantity: 2}}); err != nil {
		t.Fatalf("commit stock: %v", err)
	}
	if repo.variants[vid].AvailableQty != 3 || repo.variants[vid].ReservedQty != 0 {
		t.Fatalf("expected avail=3 reserved=0, got avail=%d reserved=%d", repo.variants[vid].AvailableQty, repo.variants[vid].ReservedQty)
	}
}
