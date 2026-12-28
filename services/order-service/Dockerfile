# Stage 1: Generate protobuf code and compile static Go binary
FROM golang:1.23-alpine AS builder

RUN apk add --no-cache git protobuf protobuf-dev

RUN go install google.golang.org/protobuf/cmd/protoc-gen-go@v1.35.1 && \
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

WORKDIR /app

COPY go.mod ./
COPY proto ./proto
COPY pkg ./pkg
COPY services/order-service ./services/order-service

RUN mkdir -p gen && \
    protoc -I proto \
      --go_out=gen --go_opt=module=github.com/portfolio/go-commerce-microservices/gen \
      --go-grpc_out=gen --go-grpc_opt=module=github.com/portfolio/go-commerce-microservices/gen \
      proto/order/v1/order.proto proto/audit/v1/audit.proto proto/catalog/v1/catalog.proto

RUN go mod tidy && \
    CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -ldflags="-s -w" -o /bin/order-service ./services/order-service/cmd

# Stage 2: Minimal non-root runtime image
FROM alpine:3.20

RUN apk add --no-cache ca-certificates wget && \
    adduser -D -u 10001 appuser

WORKDIR /app

COPY --from=builder /bin/order-service /app/order-service
COPY --from=builder /app/services/order-service/config.yaml /app/config.yaml

ENV CONFIG_PATH=/app/config.yaml

USER appuser

EXPOSE 50051 8081

ENTRYPOINT ["/app/order-service"]
