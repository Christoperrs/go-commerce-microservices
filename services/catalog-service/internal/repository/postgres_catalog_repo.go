package repository

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/portfolio/go-commerce-microservices/services/catalog-service/internal/domain"
)

type CategoryModel struct {
	ID       string  `gorm:"primaryKey;type:varchar(36)"`
	ParentID *string `gorm:"type:varchar(36)"`
	Name     string  `gorm:"type:varchar(150);not null"`
	Slug     string  `gorm:"type:varchar(160);uniqueIndex;not null"`
}

func (CategoryModel) TableName() string { return "categories" }

type ProductModel struct {
	ID          string                `gorm:"primaryKey;type:varchar(36)"`
	CategoryID  string                `gorm:"type:varchar(36);not null;index"`
	Name        string                `gorm:"type:varchar(255);not null"`
	Slug        string                `gorm:"type:varchar(255);uniqueIndex;not null"`
	Description string                `gorm:"type:text"`
	Status      string                `gorm:"type:varchar(32);not null;default:'ACTIVE'"`
	Variants    []ProductVariantModel `gorm:"foreignKey:ProductID;constraint:OnDelete:CASCADE;"`
	CreatedAt   time.Time             `gorm:"not null"`
	UpdatedAt   time.Time             `gorm:"not null"`
	DeletedAt   gorm.DeletedAt        `gorm:"index"`
}

func (ProductModel) TableName() string { return "products" }

type ProductVariantModel struct {
	ID             string         `gorm:"primaryKey;type:varchar(36)"`
	ProductID      string         `gorm:"type:varchar(36);not null;index"`
	SKU            string         `gorm:"column:sku;type:varchar(100);uniqueIndex;not null"`
	AttributesJSON string         `gorm:"type:jsonb;not null;default:'{}'"`
	PriceMinor     int64          `gorm:"type:bigint;not null"`
	WeightGrams    int32          `gorm:"not null;default:0"`
	IsActive       bool           `gorm:"not null;default:true"`
	Inventory      InventoryModel `gorm:"foreignKey:VariantID;constraint:OnDelete:CASCADE;"`
	CreatedAt      time.Time      `gorm:"not null"`
}

func (ProductVariantModel) TableName() string { return "product_variants" }

type InventoryModel struct {
	VariantID    string    `gorm:"primaryKey;type:varchar(36)"`
	AvailableQty int32     `gorm:"not null;default:0"`
	ReservedQty  int32     `gorm:"not null;default:0"`
	Version      int64     `gorm:"not null;default:1"`
	UpdatedAt    time.Time `gorm:"not null"`
}

func (InventoryModel) TableName() string { return "inventories" }

type InventoryMovementModel struct {
	ID           string    `gorm:"primaryKey;type:varchar(36)"`
	VariantID    string    `gorm:"type:varchar(36);not null;index"`
	OrderID      string    `gorm:"type:varchar(36)"`
	MovementType string    `gorm:"type:varchar(32);not null"`
	QtyDelta     int32     `gorm:"not null"`
	CreatedAt    time.Time `gorm:"not null"`
}

func (InventoryMovementModel) TableName() string { return "inventory_movements" }

// ConnectPostgres opens a GORM PostgreSQL connection with retry logic.
func ConnectPostgres(ctx context.Context, dsn string, log *zap.Logger) (*gorm.DB, error) {
	var lastErr error
	backoff := time.Second

	for attempt := 1; attempt <= 10; attempt++ {
		db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
			Logger: gormlogger.Default.LogMode(gormlogger.Warn),
		})
		if err == nil {
			sqlDB, dbErr := db.DB()
			if dbErr == nil {
				if pingErr := sqlDB.PingContext(ctx); pingErr == nil {
					sqlDB.SetMaxOpenConns(25)
					sqlDB.SetMaxIdleConns(10)
					sqlDB.SetConnMaxLifetime(30 * time.Minute)
					log.Info("connected to catalog postgresql", zap.Int("attempt", attempt))
					return db, nil
				} else {
					lastErr = pingErr
				}
			} else {
				lastErr = dbErr
			}
		} else {
			lastErr = err
		}

		log.Warn("catalog postgresql connection failed, retrying",
			zap.Int("attempt", attempt),
			zap.Duration("backoff", backoff),
			zap.Error(lastErr),
		)

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("catalog postgres connect cancelled: %w", ctx.Err())
		case <-time.After(backoff):
		}
		if backoff < 10*time.Second {
			backoff *= 2
		}
	}

	return nil, fmt.Errorf("connect catalog postgresql after retries: %w", lastErr)
}

// PostgresCatalogRepository implements domain.CatalogRepository using GORM.
type PostgresCatalogRepository struct {
	db *gorm.DB
}

func NewPostgresCatalogRepository(db *gorm.DB) *PostgresCatalogRepository {
	return &PostgresCatalogRepository{db: db}
}

func (r *PostgresCatalogRepository) AutoMigrate() error {
	if err := r.db.AutoMigrate(
		&CategoryModel{},
		&ProductModel{},
		&ProductVariantModel{},
		&InventoryModel{},
		&InventoryMovementModel{},
	); err != nil {
		return err
	}
	return r.db.Exec(
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_inv_movements_idempotency
		 ON inventory_movements(order_id, variant_id, movement_type)
		 WHERE order_id IS NOT NULL AND order_id <> ''`,
	).Error
}

func (r *PostgresCatalogRepository) CreateCategory(ctx context.Context, cat *domain.Category) error {
	var parentID *string
	if strings.TrimSpace(cat.ParentID) != "" {
		p := cat.ParentID
		parentID = &p
	}
	model := CategoryModel{
		ID:       cat.ID,
		ParentID: parentID,
		Name:     cat.Name,
		Slug:     cat.Slug,
	}
	if err := r.db.WithContext(ctx).Create(&model).Error; err != nil {
		if isUniqueViolation(err) {
			return fmt.Errorf("%w: category slug %q", domain.ErrDuplicateSKU, cat.Slug)
		}
		return fmt.Errorf("create category: %w", err)
	}
	return nil
}

func (r *PostgresCatalogRepository) CreateProduct(ctx context.Context, product *domain.Product, initialStocks map[string]int32) error {
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cat CategoryModel
		if err := tx.First(&cat, "id = ?", product.CategoryID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ErrCategoryNotFound
			}
			return fmt.Errorf("lookup category: %w", err)
		}

		pModel := ProductModel{
			ID:          product.ID,
			CategoryID:  product.CategoryID,
			Name:        product.Name,
			Slug:        product.Slug,
			Description: product.Description,
			Status:      product.Status,
			CreatedAt:   product.CreatedAt,
			UpdatedAt:   product.CreatedAt,
		}
		if err := tx.Create(&pModel).Error; err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: product slug %q", domain.ErrDuplicateSKU, product.Slug)
			}
			return fmt.Errorf("create product: %w", err)
		}

		for _, v := range product.Variants {
			attrs := strings.TrimSpace(v.AttributesJSON)
			if attrs == "" {
				attrs = "{}"
			}
			vModel := ProductVariantModel{
				ID:             v.ID,
				ProductID:      product.ID,
				SKU:            v.SKU,
				AttributesJSON: attrs,
				PriceMinor:     v.PriceMinor,
				WeightGrams:    v.WeightGrams,
				IsActive:       v.IsActive,
				CreatedAt:      now,
			}
			if err := tx.Create(&vModel).Error; err != nil {
				if isUniqueViolation(err) {
					return fmt.Errorf("%w: sku %q", domain.ErrDuplicateSKU, v.SKU)
				}
				return fmt.Errorf("create variant %s: %w", v.SKU, err)
			}

			qty := initialStocks[v.ID]
			inv := InventoryModel{
				VariantID:    v.ID,
				AvailableQty: qty,
				ReservedQty:  0,
				Version:      1,
				UpdatedAt:    now,
			}
			if err := tx.Create(&inv).Error; err != nil {
				return fmt.Errorf("create inventory for %s: %w", v.SKU, err)
			}

			if qty > 0 {
				mv := InventoryMovementModel{
					ID:           uuid.NewString(),
					VariantID:    v.ID,
					MovementType: "INITIAL_STOCK",
					QtyDelta:     qty,
					CreatedAt:    now,
				}
				if err := tx.Create(&mv).Error; err != nil {
					return fmt.Errorf("log initial stock movement: %w", err)
				}
			}
		}

		return nil
	})
}

func (r *PostgresCatalogRepository) GetProductByID(ctx context.Context, id string) (*domain.Product, error) {
	var model ProductModel
	err := r.db.WithContext(ctx).
		Preload("Variants.Inventory").
		First(&model, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.ErrProductNotFound
		}
		return nil, fmt.Errorf("get product %s: %w", id, err)
	}
	return toDomainProduct(&model), nil
}

func (r *PostgresCatalogRepository) ListProducts(ctx context.Context, filter domain.ListProductsFilter) (*domain.ListProductsResult, error) {
	page := filter.Page
	if page <= 0 {
		page = 1
	}
	pageSize := filter.PageSize
	if pageSize <= 0 || pageSize > 100 {
		pageSize = 20
	}

	q := r.db.WithContext(ctx).Model(&ProductModel{})
	if filter.CategoryID != "" {
		q = q.Where("category_id = ?", filter.CategoryID)
	}
	if filter.Search != "" {
		pattern := "%" + filter.Search + "%"
		q = q.Where("name ILIKE ? OR description ILIKE ?", pattern, pattern)
	}

	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, fmt.Errorf("count products: %w", err)
	}

	var models []ProductModel
	if err := q.
		Preload("Variants.Inventory").
		Order("created_at DESC").
		Offset(int((page - 1) * pageSize)).
		Limit(int(pageSize)).
		Find(&models).Error; err != nil {
		return nil, fmt.Errorf("list products: %w", err)
	}

	products := make([]domain.Product, 0, len(models))
	for i := range models {
		products = append(products, *toDomainProduct(&models[i]))
	}

	return &domain.ListProductsResult{
		Products: products,
		Total:    total,
		Page:     page,
		PageSize: pageSize,
	}, nil
}

func (r *PostgresCatalogRepository) GetVariantsByIDs(ctx context.Context, ids []string) ([]domain.ProductVariant, error) {
	if len(ids) == 0 {
		return []domain.ProductVariant{}, nil
	}

	var models []ProductVariantModel
	if err := r.db.WithContext(ctx).
		Preload("Inventory").
		Where("id IN ? AND is_active = TRUE", ids).
		Find(&models).Error; err != nil {
		return nil, fmt.Errorf("get variants by ids: %w", err)
	}

	productIDs := make([]string, 0, len(models))
	for _, m := range models {
		productIDs = append(productIDs, m.ProductID)
	}
	productNames := map[string]string{}
	if len(productIDs) > 0 {
		var prods []ProductModel
		if err := r.db.WithContext(ctx).Select("id", "name").Where("id IN ?", productIDs).Find(&prods).Error; err == nil {
			for _, p := range prods {
				productNames[p.ID] = p.Name
			}
		}
	}

	variants := make([]domain.ProductVariant, 0, len(models))
	for _, m := range models {
		variants = append(variants, domain.ProductVariant{
			ID:             m.ID,
			ProductID:      m.ProductID,
			ProductName:    productNames[m.ProductID],
			SKU:            m.SKU,
			AttributesJSON: m.AttributesJSON,
			PriceMinor:     m.PriceMinor,
			WeightGrams:    m.WeightGrams,
			AvailableQty:   m.Inventory.AvailableQty,
			ReservedQty:    m.Inventory.ReservedQty,
			IsActive:       m.IsActive,
		})
	}
	return variants, nil
}

func (r *PostgresCatalogRepository) RestockVariant(ctx context.Context, variantID string, quantity int32) (*domain.ProductVariant, error) {
	now := time.Now().UTC()
	err := r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.Exec(
			`UPDATE inventories SET available_qty = available_qty + ?, version = version + 1, updated_at = ? WHERE variant_id = ?`,
			quantity, now, variantID,
		)
		if res.Error != nil {
			return fmt.Errorf("restock variant: %w", res.Error)
		}
		if res.RowsAffected == 0 {
			return domain.ErrVariantNotFound
		}

		mv := InventoryMovementModel{
			ID:           uuid.NewString(),
			VariantID:    variantID,
			MovementType: "RESTOCK",
			QtyDelta:     quantity,
			CreatedAt:    now,
		}
		return tx.Create(&mv).Error
	})
	if err != nil {
		return nil, err
	}

	variants, err := r.GetVariantsByIDs(ctx, []string{variantID})
	if err != nil {
		return nil, err
	}
	if len(variants) == 0 {
		return nil, domain.ErrVariantNotFound
	}
	return &variants[0], nil
}

// ReserveStock atomically moves available_qty -> reserved_qty inside a single SQL
// transaction. The conditional WHERE available_qty >= ? prevents overselling under
// concurrent flash-sale checkouts, and inventory_movements enforces idempotency per order_id.
func (r *PostgresCatalogRepository) ReserveStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, item := range items {
			if orderID != "" {
				exists, err := hasMovement(tx, orderID, item.VariantID, "RESERVE")
				if err != nil {
					return err
				}
				if exists {
					continue
				}
			}

			res := tx.Exec(
				`UPDATE inventories
				 SET available_qty = available_qty - ?, reserved_qty = reserved_qty + ?, version = version + 1, updated_at = ?
				 WHERE variant_id = ? AND available_qty >= ?`,
				item.Quantity, item.Quantity, now, item.VariantID, item.Quantity,
			)
			if res.Error != nil {
				return fmt.Errorf("reserve stock %s: %w", item.VariantID, res.Error)
			}
			if res.RowsAffected == 0 {
				return fmt.Errorf("%w: variant %s", domain.ErrInsufficientStock, item.VariantID)
			}

			mv := InventoryMovementModel{
				ID:           uuid.NewString(),
				VariantID:    item.VariantID,
				OrderID:      orderID,
				MovementType: "RESERVE",
				QtyDelta:     -item.Quantity,
				CreatedAt:    now,
			}
			if err := tx.Create(&mv).Error; err != nil {
				return fmt.Errorf("log reserve movement: %w", err)
			}
		}
		return nil
	})
}

// ReleaseStock atomically returns reserved_qty -> available_qty (used for Saga
// compensation, order cancellation, or order expiration). Idempotent per order_id.
func (r *PostgresCatalogRepository) ReleaseStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, item := range items {
			if orderID != "" {
				exists, err := hasMovement(tx, orderID, item.VariantID, "RELEASE")
				if err != nil {
					return err
				}
				if exists {
					continue
				}
			}

			res := tx.Exec(
				`UPDATE inventories
				 SET available_qty = available_qty + ?, reserved_qty = reserved_qty - ?, version = version + 1, updated_at = ?
				 WHERE variant_id = ? AND reserved_qty >= ?`,
				item.Quantity, item.Quantity, now, item.VariantID, item.Quantity,
			)
			if res.Error != nil {
				return fmt.Errorf("release stock %s: %w", item.VariantID, res.Error)
			}
			if res.RowsAffected == 0 {
				return fmt.Errorf("%w: cannot release variant %s", domain.ErrInsufficientStock, item.VariantID)
			}

			mv := InventoryMovementModel{
				ID:           uuid.NewString(),
				VariantID:    item.VariantID,
				OrderID:      orderID,
				MovementType: "RELEASE",
				QtyDelta:     item.Quantity,
				CreatedAt:    now,
			}
			if err := tx.Create(&mv).Error; err != nil {
				return fmt.Errorf("log release movement: %w", err)
			}
		}
		return nil
	})
}

// CommitStock permanently deducts reserved_qty once payment succeeds. Idempotent per order_id.
func (r *PostgresCatalogRepository) CommitStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	now := time.Now().UTC()
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		for _, item := range items {
			if orderID != "" {
				exists, err := hasMovement(tx, orderID, item.VariantID, "COMMIT")
				if err != nil {
					return err
				}
				if exists {
					continue
				}
			}

			res := tx.Exec(
				`UPDATE inventories
				 SET reserved_qty = reserved_qty - ?, version = version + 1, updated_at = ?
				 WHERE variant_id = ? AND reserved_qty >= ?`,
				item.Quantity, now, item.VariantID, item.Quantity,
			)
			if res.Error != nil {
				return fmt.Errorf("commit stock %s: %w", item.VariantID, res.Error)
			}
			if res.RowsAffected == 0 {
				return fmt.Errorf("%w: cannot commit variant %s", domain.ErrInsufficientStock, item.VariantID)
			}

			mv := InventoryMovementModel{
				ID:           uuid.NewString(),
				VariantID:    item.VariantID,
				OrderID:      orderID,
				MovementType: "COMMIT",
				QtyDelta:     -item.Quantity,
				CreatedAt:    now,
			}
			if err := tx.Create(&mv).Error; err != nil {
				return fmt.Errorf("log commit movement: %w", err)
			}
		}
		return nil
	})
}

func hasMovement(tx *gorm.DB, orderID, variantID, movementType string) (bool, error) {
	var count int64
	if err := tx.Model(&InventoryMovementModel{}).
		Where("order_id = ? AND variant_id = ? AND movement_type = ?", orderID, variantID, movementType).
		Count(&count).Error; err != nil {
		return false, fmt.Errorf("check movement idempotency: %w", err)
	}
	return count > 0, nil
}

func toDomainProduct(m *ProductModel) *domain.Product {
	variants := make([]domain.ProductVariant, 0, len(m.Variants))
	for _, v := range m.Variants {
		variants = append(variants, domain.ProductVariant{
			ID:             v.ID,
			ProductID:      v.ProductID,
			ProductName:    m.Name,
			SKU:            v.SKU,
			AttributesJSON: v.AttributesJSON,
			PriceMinor:     v.PriceMinor,
			WeightGrams:    v.WeightGrams,
			AvailableQty:   v.Inventory.AvailableQty,
			ReservedQty:    v.Inventory.ReservedQty,
			IsActive:       v.IsActive,
		})
	}
	return &domain.Product{
		ID:          m.ID,
		CategoryID:  m.CategoryID,
		Name:        m.Name,
		Slug:        m.Slug,
		Description: m.Description,
		Status:      m.Status,
		Variants:    variants,
		CreatedAt:   m.CreatedAt,
	}
}

func isUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate key") || strings.Contains(msg, "unique constraint")
}
