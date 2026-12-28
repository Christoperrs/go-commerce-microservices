package usecase

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/domain"
)

// CreateProductInput carries validated product + variant creation parameters.
type CreateProductInput struct {
	CategoryID  string
	Name        string
	Slug        string
	Description string
	Variants    []domain.VariantInput
}

// CatalogUsecase implements catalog & inventory business rules.
type CatalogUsecase struct {
	repo domain.CatalogRepository
}

func NewCatalogUsecase(repo domain.CatalogRepository) *CatalogUsecase {
	return &CatalogUsecase{repo: repo}
}

func (u *CatalogUsecase) CreateCategory(ctx context.Context, parentID, name, slug string) (*domain.Category, error) {
	name = strings.TrimSpace(name)
	slug = strings.ToLower(strings.TrimSpace(slug))
	if name == "" {
		return nil, fmt.Errorf("%w: category name is required", domain.ErrInvalidInput)
	}
	if slug == "" {
		slug = slugify(name)
	}

	cat := &domain.Category{
		ID:       uuid.NewString(),
		ParentID: strings.TrimSpace(parentID),
		Name:     name,
		Slug:     slug,
	}
	if err := u.repo.CreateCategory(ctx, cat); err != nil {
		return nil, err
	}
	return cat, nil
}

func (u *CatalogUsecase) CreateProduct(ctx context.Context, input CreateProductInput) (*domain.Product, error) {
	catID := strings.TrimSpace(input.CategoryID)
	name := strings.TrimSpace(input.Name)
	slug := strings.ToLower(strings.TrimSpace(input.Slug))

	if catID == "" {
		return nil, fmt.Errorf("%w: category_id is required", domain.ErrInvalidInput)
	}
	if name == "" {
		return nil, fmt.Errorf("%w: product name is required", domain.ErrInvalidInput)
	}
	if slug == "" {
		slug = slugify(name)
	}
	if len(input.Variants) == 0 {
		return nil, fmt.Errorf("%w: at least one variant is required", domain.ErrInvalidInput)
	}

	productID := uuid.NewString()
	variants := make([]domain.ProductVariant, 0, len(input.Variants))
	initialStocks := make(map[string]int32, len(input.Variants))

	for i, vi := range input.Variants {
		sku := strings.TrimSpace(vi.SKU)
		if sku == "" {
			return nil, fmt.Errorf("%w: variant[%d].sku is required", domain.ErrInvalidInput, i)
		}
		if vi.PriceMinor < 0 {
			return nil, fmt.Errorf("%w: variant[%d].price_minor cannot be negative", domain.ErrInvalidInput, i)
		}
		if vi.WeightGrams < 0 {
			return nil, fmt.Errorf("%w: variant[%d].weight_grams cannot be negative", domain.ErrInvalidInput, i)
		}
		if vi.InitialStock < 0 {
			return nil, fmt.Errorf("%w: variant[%d].initial_stock cannot be negative", domain.ErrInvalidInput, i)
		}

		vid := uuid.NewString()
		variants = append(variants, domain.ProductVariant{
			ID:             vid,
			ProductID:      productID,
			ProductName:    name,
			SKU:            sku,
			AttributesJSON: vi.AttributesJSON,
			PriceMinor:     vi.PriceMinor,
			WeightGrams:    vi.WeightGrams,
			AvailableQty:   vi.InitialStock,
			ReservedQty:    0,
			IsActive:       true,
		})
		initialStocks[vid] = vi.InitialStock
	}

	product := &domain.Product{
		ID:          productID,
		CategoryID:  catID,
		Name:        name,
		Slug:        slug,
		Description: strings.TrimSpace(input.Description),
		Status:      "ACTIVE",
		Variants:    variants,
		CreatedAt:   time.Now().UTC(),
	}

	if err := u.repo.CreateProduct(ctx, product, initialStocks); err != nil {
		return nil, err
	}
	return product, nil
}

func (u *CatalogUsecase) GetProduct(ctx context.Context, id string) (*domain.Product, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return nil, fmt.Errorf("%w: product id is required", domain.ErrInvalidInput)
	}
	return u.repo.GetProductByID(ctx, id)
}

func (u *CatalogUsecase) ListProducts(ctx context.Context, filter domain.ListProductsFilter) (*domain.ListProductsResult, error) {
	filter.CategoryID = strings.TrimSpace(filter.CategoryID)
	filter.Search = strings.TrimSpace(filter.Search)
	if filter.Page <= 0 {
		filter.Page = 1
	}
	if filter.PageSize <= 0 || filter.PageSize > 100 {
		filter.PageSize = 20
	}
	return u.repo.ListProducts(ctx, filter)
}

func (u *CatalogUsecase) GetVariantsByIDs(ctx context.Context, ids []string) ([]domain.ProductVariant, error) {
	clean := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, ok := seen[id]; !ok {
			seen[id] = struct{}{}
			clean = append(clean, id)
		}
	}
	if len(clean) == 0 {
		return []domain.ProductVariant{}, nil
	}
	return u.repo.GetVariantsByIDs(ctx, clean)
}

func (u *CatalogUsecase) RestockVariant(ctx context.Context, variantID string, quantity int32) (*domain.ProductVariant, error) {
	variantID = strings.TrimSpace(variantID)
	if variantID == "" {
		return nil, fmt.Errorf("%w: variant_id is required", domain.ErrInvalidInput)
	}
	if quantity <= 0 {
		return nil, fmt.Errorf("%w: quantity must be greater than zero", domain.ErrInvalidInput)
	}
	return u.repo.RestockVariant(ctx, variantID, quantity)
}

func (u *CatalogUsecase) ReserveStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	normalized, err := normalizeStockItems(items)
	if err != nil {
		return err
	}
	return u.repo.ReserveStock(ctx, strings.TrimSpace(orderID), normalized)
}

func (u *CatalogUsecase) ReleaseStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	normalized, err := normalizeStockItems(items)
	if err != nil {
		return err
	}
	return u.repo.ReleaseStock(ctx, strings.TrimSpace(orderID), normalized)
}

func (u *CatalogUsecase) CommitStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	normalized, err := normalizeStockItems(items)
	if err != nil {
		return err
	}
	return u.repo.CommitStock(ctx, strings.TrimSpace(orderID), normalized)
}

// normalizeStockItems merges duplicate variant IDs and sorts them lexicographically
// to avoid PostgreSQL deadlocks when concurrent transactions lock multiple SKUs.
func normalizeStockItems(items []domain.StockItem) ([]domain.StockItem, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: stock items cannot be empty", domain.ErrInvalidInput)
	}
	agg := make(map[string]int32, len(items))
	for i, it := range items {
		vid := strings.TrimSpace(it.VariantID)
		if vid == "" {
			return nil, fmt.Errorf("%w: item[%d].variant_id is required", domain.ErrInvalidInput, i)
		}
		if it.Quantity <= 0 {
			return nil, fmt.Errorf("%w: item[%d].quantity must be positive", domain.ErrInvalidInput, i)
		}
		agg[vid] += it.Quantity
	}

	keys := make([]string, 0, len(agg))
	for k := range agg {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	out := make([]domain.StockItem, 0, len(keys))
	for _, k := range keys {
		out = append(out, domain.StockItem{VariantID: k, Quantity: agg[k]})
	}
	return out, nil
}

func slugify(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, " ", "-")
	return s
}
