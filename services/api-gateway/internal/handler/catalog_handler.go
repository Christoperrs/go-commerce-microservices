package handler

import (
	"errors"
	"net/http"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/middleware"
)

// CatalogHandler exposes catalog & inventory REST endpoints backed by catalog-service.
type CatalogHandler struct {
	client domain.CatalogServiceClient
	log    *zap.Logger
}

func NewCatalogHandler(client domain.CatalogServiceClient, log *zap.Logger) *CatalogHandler {
	if log == nil {
		log = zap.NewNop()
	}
	return &CatalogHandler{client: client, log: log}
}

func (h *CatalogHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST("/categories", h.CreateCategory)

	products := rg.Group("/products")
	{
		products.POST("", h.CreateProduct)
		products.GET("", h.ListProducts)
		products.GET("/:id", h.GetProduct)
	}

	rg.POST("/inventory/:variant_id/restock", h.RestockVariant)
}

func (h *CatalogHandler) CreateCategory(c *gin.Context) {
	var req domain.CreateCategoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	cat, err := h.client.CreateCategory(c.Request.Context(), req)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, domain.APIResponse{
		Success:   true,
		Data:      cat,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *CatalogHandler) CreateProduct(c *gin.Context) {
	var req domain.CreateProductRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	prod, err := h.client.CreateProduct(c.Request.Context(), req)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, domain.APIResponse{
		Success:   true,
		Data:      prod,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *CatalogHandler) GetProduct(c *gin.Context) {
	prod, err := h.client.GetProduct(c.Request.Context(), c.Param("id"))
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      prod,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *CatalogHandler) ListProducts(c *gin.Context) {
	res, err := h.client.ListProducts(
		c.Request.Context(),
		c.Query("category_id"),
		c.Query("search"),
		parsePositiveInt32(c.Query("page"), 1),
		parsePositiveInt32(c.Query("page_size"), 20),
	)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      res,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *CatalogHandler) RestockVariant(c *gin.Context) {
	var req domain.RestockRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	v, err := h.client.RestockVariant(c.Request.Context(), c.Param("variant_id"), req.Quantity)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      v,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *CatalogHandler) writeError(c *gin.Context, err error) {
	reqID := middleware.RequestIDFromGin(c)
	switch {
	case errors.Is(err, domain.ErrNotFound):
		c.JSON(http.StatusNotFound, domain.APIResponse{Success: false, Error: err.Error(), RequestID: reqID})
	case errors.Is(err, domain.ErrInvalidInput):
		c.JSON(http.StatusBadRequest, domain.APIResponse{Success: false, Error: err.Error(), RequestID: reqID})
	case errors.Is(err, domain.ErrConflict):
		c.JSON(http.StatusConflict, domain.APIResponse{Success: false, Error: err.Error(), RequestID: reqID})
	case errors.Is(err, domain.ErrUpstreamUnavailable):
		c.JSON(http.StatusServiceUnavailable, domain.APIResponse{Success: false, Error: err.Error(), RequestID: reqID})
	default:
		h.log.Error("unhandled catalog handler error", zap.String("request_id", reqID), zap.Error(err))
		c.JSON(http.StatusInternalServerError, domain.APIResponse{Success: false, Error: "internal server error", RequestID: reqID})
	}
}
