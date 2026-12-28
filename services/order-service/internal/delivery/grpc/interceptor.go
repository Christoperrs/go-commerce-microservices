package grpcdelivery

import (
	"context"
	"runtime/debug"
	"time"

	"go.uber.org/zap"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/portfolio/go-commerce-microservices/services/order-service/internal/usecase"
)

const requestIDMetadataKey = "x-request-id"

// UnaryLoggingInterceptor extracts x-request-id from incoming gRPC metadata,
// recovers from panics, and emits structured Zap request logs.
func UnaryLoggingInterceptor(log *zap.Logger) grpc.UnaryServerInterceptor {
	return func(
		ctx context.Context,
		req any,
		info *grpc.UnaryServerInfo,
		handler grpc.UnaryHandler,
	) (resp any, err error) {
		start := time.Now()
		reqID := extractRequestID(ctx)
		if reqID != "" {
			ctx = usecase.WithRequestID(ctx, reqID)
		}

		defer func() {
			if r := recover(); r != nil {
				log.Error("panic recovered in grpc handler",
					zap.String("method", info.FullMethod),
					zap.String("request_id", reqID),
					zap.Any("panic", r),
					zap.ByteString("stack", debug.Stack()),
				)
				err = status.Error(codes.Internal, "internal server error")
			}
		}()

		resp, err = handler(ctx, req)

		st, _ := status.FromError(err)
		fields := []zap.Field{
			zap.String("method", info.FullMethod),
			zap.String("grpc_code", st.Code().String()),
			zap.Duration("duration", time.Since(start)),
			zap.String("request_id", reqID),
		}
		if err != nil {
			fields = append(fields, zap.Error(err))
			log.Warn("grpc request completed with error", fields...)
		} else {
			log.Info("grpc request completed", fields...)
		}

		return resp, err
	}
}

func extractRequestID(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	values := md.Get(requestIDMetadataKey)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}
