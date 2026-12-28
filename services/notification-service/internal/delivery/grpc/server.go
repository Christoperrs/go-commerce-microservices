package grpcdelivery

import (
	"context"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	auditv1 "github.com/portfolio/go-commerce-microservices/gen/proto/audit/v1"
	"github.com/portfolio/go-commerce-microservices/services/notification-service/internal/domain"
)

// AuditGRPCServer exposes MongoDB notification audit logs over gRPC.
type AuditGRPCServer struct {
	auditv1.UnimplementedAuditServiceServer
	repo domain.AuditRepository
}

// NewAuditGRPCServer constructs an AuditGRPCServer.
func NewAuditGRPCServer(repo domain.AuditRepository) *AuditGRPCServer {
	return &AuditGRPCServer{repo: repo}
}

// GetOrderAudit returns all notification audit entries for the requested order ID.
func (s *AuditGRPCServer) GetOrderAudit(ctx context.Context, req *auditv1.GetOrderAuditRequest) (*auditv1.GetOrderAuditResponse, error) {
	orderID := strings.TrimSpace(req.GetOrderId())
	if orderID == "" {
		return nil, status.Error(codes.InvalidArgument, "order_id is required")
	}

	entries, err := s.repo.FindByOrderID(ctx, orderID)
	if err != nil {
		return nil, status.Error(codes.Internal, "failed to query audit logs")
	}

	events := make([]*auditv1.AuditEvent, 0, len(entries))
	for _, e := range entries {
		events = append(events, &auditv1.AuditEvent{
			Id:        e.ID,
			OrderId:   e.OrderID,
			EventType: e.EventType,
			Status:    e.Status,
			Message:   e.Message,
			RequestId: e.RequestID,
			CreatedAt: e.CreatedAt.UTC().Format(time.RFC3339),
		})
	}

	return &auditv1.GetOrderAuditResponse{Events: events}, nil
}
