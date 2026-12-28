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

	catalogv1 "github.com/portfolio/go-commerce-microservices/gen/proto/catalog/v1"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/domain"
	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/usecase"
)

const (
	defaultCatalogTimeout = 5 * time.Second
	requestIDMetadataKey  = "x-request-id"
)

// CatalogGRPCClient implements domain.CatalogClient using gRPC.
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

func (c *CatalogGRPCClient) GetVariantsByIDs(ctx context.Context, ids []string) ([]domain.VariantSnapshot, error) {
	rpcCtx, cancel := withMetadataAndTimeout(ctx)
	defer cancel()

	resp, err := c.client.GetVariantsByIDs(rpcCtx, &catalogv1.GetVariantsByIDsRequest{
		VariantIds: ids,
	})
	if err != nil {
		return nil, mapCatalogError(err)
	}

	out := make([]domain.VariantSnapshot, 0, len(resp.GetVariants()))
	for _, v := range resp.GetVariants() {
		out = append(out, domain.VariantSnapshot{
			ID:          v.GetId(),
			ProductName: v.GetProductName(),
			SKU:         v.GetSku(),
			PriceMinor:  v.GetPriceMinor(),
			IsActive:    v.GetIsActive(),
		})
	}
	return out, nil
}

func (c *CatalogGRPCClient) ReserveStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	rpcCtx, cancel := withMetadataAndTimeout(ctx)
	defer cancel()

	_, err := c.client.ReserveStock(rpcCtx, &catalogv1.ReserveStockRequest{
		OrderId: orderID,
		Items:   toProtoStockItems(items),
	})
	return mapCatalogError(err)
}

func (c *CatalogGRPCClient) ReleaseStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	rpcCtx, cancel := withMetadataAndTimeout(ctx)
	defer cancel()

	_, err := c.client.ReleaseStock(rpcCtx, &catalogv1.ReleaseStockRequest{
		OrderId: orderID,
		Items:   toProtoStockItems(items),
	})
	return mapCatalogError(err)
}

func (c *CatalogGRPCClient) CommitStock(ctx context.Context, orderID string, items []domain.StockItem) error {
	rpcCtx, cancel := withMetadataAndTimeout(ctx)
	defer cancel()

	_, err := c.client.CommitStock(rpcCtx, &catalogv1.CommitStockRequest{
		OrderId: orderID,
		Items:   toProtoStockItems(items),
	})
	return mapCatalogError(err)
}

func toProtoStockItems(items []domain.StockItem) []*catalogv1.StockItem {
	out := make([]*catalogv1.StockItem, 0, len(items))
	for _, it := range items {
		out = append(out, &catalogv1.StockItem{
			VariantId: it.VariantID,
			Quantity:  it.Quantity,
		})
	}
	return out
}

func withMetadataAndTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if reqID := usecase.RequestIDFromContext(ctx); reqID != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, requestIDMetadataKey, reqID)
	}
	return context.WithTimeout(ctx, defaultCatalogTimeout)
}

func mapCatalogError(err error) error {
	if err == nil {
		return nil
	}
	st, ok := status.FromError(err)
	if !ok {
		return err
	}
	switch st.Code() {
	case codes.ResourceExhausted:
		return fmt.Errorf("%w: %s", domain.ErrInsufficientStock, st.Message())
	case codes.InvalidArgument, codes.NotFound:
		return fmt.Errorf("%w: %s", domain.ErrInvalidOrder, st.Message())
	default:
		return err
	}
}
