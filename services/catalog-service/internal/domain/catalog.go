package domain

import (
	"context"
	"errors"
	"time"
)

var (
	// ErrCategoryNotFound is returned when a category does not exist.
	ErrCategoryNotFound = errors.New("category not found")
	// ErrProductNotFound is returned when a product does not exist.
	ErrProductNotFound = errors.New("product not found")
	// ErrVariantNotFound is returned when a product variant does not exist.
	ErrVariantNotFound = errors.New("variant not found")
	// ErrInvalidInput is returned when catalog input fails validation.
	ErrInvalidInput = errors.New("invalid catalog input")
	// ErrInsufficientStock is returned when atomic stock reservation/release/commit fails.
	ErrInsufficientStock = errors.New("insufficient stock")
	// ErrDuplicateSKU is returned when creating a variant with an existing SKU or slug.
	ErrDuplicateSKU = errors.New("duplicate sku or slug")
)

// Category groups products in a hierarchical tree.
type Category struct {
	ID       string
	ParentID string
	Name     string
	Slug     string
}

// ProductVariant is a sellable SKU with its own price, attributes, and inventory row.
type ProductVariant struct {
	ID             string
	ProductID      string
	ProductName    string
	SKU            string
	AttributesJSON string
	PriceMinor     int64
	WeightGrams    int32
	AvailableQty   int32
	ReservedQty    int32
	IsActive       bool
}

// Product is a catalog item that owns one or more ProductVariants.
type Product struct {
	ID          string
	CategoryID  string
	Name        string
	Slug        string
	Description string
	Status      string
	Variants    []ProductVariant
	CreatedAt   time.Time
}

// VariantInput carries creation fields for a new SKU variant and its initial stock.
type VariantInput struct {
	SKU            string
	AttributesJSON string
	PriceMinor     int64
	WeightGrams    int32
	InitialStock   int32
}

// StockItem identifies a variant and quantity for atomic inventory mutations.
type StockItem struct {
	VariantID string
	Quantity  int32
}

// ListProductsFilter defines filtering and pagination for ListProducts.
type ListProductsFilter struct {
	CategoryID string
	Search     string
	Page       int32
	PageSize   int32
}

// ListProductsResult holds a page of products plus total count.
type ListProductsResult struct {
	Products []Product
	Total    int64
	Page     int32
	PageSize int32
}

// CatalogRepository defines SQL persistence operations for catalog & inventory.
type CatalogRepository interface {
	CreateCategory(ctx context.Context, cat *Category) error
	CreateProduct(ctx context.Context, product *Product, initialStocks map[string]int32) error
	GetProductByID(ctx context.Context, id string) (*Product, error)
	ListProducts(ctx context.Context, filter ListProductsFilter) (*ListProductsResult, error)
	GetVariantsByIDs(ctx context.Context, ids []string) ([]ProductVariant, error)
	RestockVariant(ctx context.Context, variantID string, quantity int32) (*ProductVariant, error)
	ReserveStock(ctx context.Context, orderID string, items []StockItem) error
	ReleaseStock(ctx context.Context, orderID string, items []StockItem) error
	CommitStock(ctx context.Context, orderID string, items []StockItem) error
}
