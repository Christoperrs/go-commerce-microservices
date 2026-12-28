package handler

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"

	"github.com/portfolio/go-commerce-microservices/pkg/auth"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/api-gateway/internal/middleware"
)

type OrderHandler struct {
	orderClient domain.OrderServiceClient
	auditClient domain.AuditServiceClient
	cache       domain.OrderCache
	log         *zap.Logger
}

func NewOrderHandler(
	orderClient domain.OrderServiceClient,
	auditClient domain.AuditServiceClient,
	cache domain.OrderCache,
	log *zap.Logger,
) *OrderHandler {
	if log == nil {
		log = zap.NewNop()
	}
	return &OrderHandler{
		orderClient: orderClient,
		auditClient: auditClient,
		cache:       cache,
		log:         log,
	}
}

func (h *OrderHandler) RegisterRoutes(rg *gin.RouterGroup) {
	rg.POST("/vouchers", h.CreateVoucher)

	orders := rg.Group("/orders")
	{
		orders.POST("", h.CreateOrder)
		orders.GET("", h.ListOrders)
		orders.GET("/:id", h.GetOrder)
		orders.PATCH("/:id/status", h.UpdateOrderStatus)
		orders.POST("/:id/payments", h.ProcessPayment)
		orders.GET("/:id/audit", h.GetOrderAudit)
		orders.GET("/:id/summary", h.GetOrderSummary)
	}
}

func (h *OrderHandler) CreateVoucher(c *gin.Context) {
	var req domain.CreateVoucherRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	v, err := h.orderClient.CreateVoucher(c.Request.Context(), req)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusCreated, domain.APIResponse{
		Success:   true,
		Data:      v,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *OrderHandler) CreateOrder(c *gin.Context) {
	var req domain.CreateOrderRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	if req.IdempotencyKey == "" {
		req.IdempotencyKey = strings.TrimSpace(c.GetHeader("Idempotency-Key"))
	}

	if user, ok := middleware.AuthUserFromGin(c); ok {
		if user.Role != auth.RoleAdmin || req.CustomerID == "" {
			req.CustomerID = user.UserID
		}
		if user.Role != auth.RoleAdmin || req.CustomerEmail == "" {
			req.CustomerEmail = user.Email
		}
	}

	order, err := h.orderClient.CreateOrder(c.Request.Context(), req)
	if err != nil {
		h.writeError(c, err)
		return
	}

	if h.cache != nil {
		if err := h.cache.SetOrder(c.Request.Context(), order); err != nil {
			h.log.Warn("failed to warm order cache", zap.String("order_id", order.ID), zap.Error(err))
		}
	}

	c.JSON(http.StatusCreated, domain.APIResponse{
		Success:   true,
		Data:      order,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *OrderHandler) ListOrders(c *gin.Context) {
	customerID := c.Query("customer_id")
	if user, ok := middleware.AuthUserFromGin(c); ok && user.Role != auth.RoleAdmin {
		customerID = user.UserID
	}

	res, err := h.orderClient.ListOrders(
		c.Request.Context(),
		customerID,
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

func (h *OrderHandler) GetOrder(c *gin.Context) {
	id := c.Param("id")
	ctx := c.Request.Context()

	if h.cache != nil {
		cached, err := h.cache.GetOrder(ctx, id)
		if err != nil {
			h.log.Warn("redis cache read error", zap.String("order_id", id), zap.Error(err))
		} else if cached != nil {
			if !h.canAccessOrder(c, cached) {
				return
			}
			hit := true
			c.JSON(http.StatusOK, domain.APIResponse{
				Success:   true,
				Data:      cached,
				RequestID: middleware.RequestIDFromGin(c),
				CacheHit:  &hit,
			})
			return
		}
	}

	order, err := h.orderClient.GetOrder(ctx, id)
	if err != nil {
		h.writeError(c, err)
		return
	}
	if !h.canAccessOrder(c, order) {
		return
	}

	if h.cache != nil {
		if err := h.cache.SetOrder(ctx, order); err != nil {
			h.log.Warn("redis cache write error", zap.String("order_id", id), zap.Error(err))
		}
	}

	hit := false
	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      order,
		RequestID: middleware.RequestIDFromGin(c),
		CacheHit:  &hit,
	})
}

func (h *OrderHandler) UpdateOrderStatus(c *gin.Context) {
	id := c.Param("id")
	var req domain.UpdateOrderStatusRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	ctx := c.Request.Context()
	order, err := h.orderClient.UpdateOrderStatus(ctx, id, req.Status)
	if err != nil {
		h.writeError(c, err)
		return
	}

	if h.cache != nil {
		if err := h.cache.InvalidateOrder(ctx, id); err != nil {
			h.log.Warn("failed to invalidate order cache", zap.String("order_id", id), zap.Error(err))
		}
	}

	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      order,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *OrderHandler) ProcessPayment(c *gin.Context) {
	id := c.Param("id")
	var req domain.ProcessPaymentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, domain.APIResponse{
			Success:   false,
			Error:     err.Error(),
			RequestID: middleware.RequestIDFromGin(c),
		})
		return
	}

	ctx := c.Request.Context()
	res, err := h.orderClient.ProcessPayment(ctx, id, req)
	if err != nil {
		h.writeError(c, err)
		return
	}

	if h.cache != nil {
		_ = h.cache.InvalidateOrder(ctx, id)
	}

	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      res,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *OrderHandler) GetOrderAudit(c *gin.Context) {
	id := c.Param("id")
	if user, ok := middleware.AuthUserFromGin(c); ok && user.Role != auth.RoleAdmin {
		order, err := h.orderClient.GetOrder(c.Request.Context(), id)
		if err != nil {
			h.writeError(c, err)
			return
		}
		if !h.canAccessOrder(c, order) {
			return
		}
	}

	events, err := h.auditClient.GetOrderAudit(c.Request.Context(), id)
	if err != nil {
		h.writeError(c, err)
		return
	}
	c.JSON(http.StatusOK, domain.APIResponse{
		Success:   true,
		Data:      events,
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *OrderHandler) GetOrderSummary(c *gin.Context) {
	id := c.Param("id")
	g, ctx := errgroup.WithContext(c.Request.Context())

	var order *domain.OrderDTO
	var auditEvents []domain.AuditEventDTO

	g.Go(func() error {
		var err error
		order, err = h.orderClient.GetOrder(ctx, id)
		return err
	})

	g.Go(func() error {
		var err error
		auditEvents, err = h.auditClient.GetOrderAudit(ctx, id)
		if err != nil {
			h.log.Warn("audit lookup failed during summary fan-out", zap.String("order_id", id), zap.Error(err))
			auditEvents = []domain.AuditEventDTO{}
			return nil
		}
		return nil
	})

	if err := g.Wait(); err != nil {
		h.writeError(c, err)
		return
	}
	if !h.canAccessOrder(c, order) {
		return
	}

	c.JSON(http.StatusOK, domain.APIResponse{
		Success: true,
		Data: domain.OrderSummaryDTO{
			Order:       order,
			AuditEvents: auditEvents,
		},
		RequestID: middleware.RequestIDFromGin(c),
	})
}

func (h *OrderHandler) canAccessOrder(c *gin.Context, order *domain.OrderDTO) bool {
	user, ok := middleware.AuthUserFromGin(c)
	if !ok {
		return true
	}
	if user.Role == auth.RoleAdmin || order.CustomerID == user.UserID {
		return true
	}
	c.JSON(http.StatusForbidden, domain.APIResponse{
		Success:   false,
		Error:     "forbidden: you do not have access to this order",
		RequestID: middleware.RequestIDFromGin(c),
	})
	return false
}

func (h *OrderHandler) writeError(c *gin.Context, err error) {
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
		h.log.Error("unhandled handler error", zap.String("request_id", reqID), zap.Error(err))
		c.JSON(http.StatusInternalServerError, domain.APIResponse{Success: false, Error: "internal server error", RequestID: reqID})
	}
}

func parsePositiveInt32(raw string, fallback int32) int32 {
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		return fallback
	}
	return int32(v)
}
