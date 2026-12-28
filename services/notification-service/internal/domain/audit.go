package domain

import (
	"context"
	"time"
)

// AuditLog stores an immutable record of processed order notifications in MongoDB.
type AuditLog struct {
	ID             string    `bson:"_id" json:"id"`
	OrderID        string    `bson:"order_id" json:"order_id"`
	CustomerID     string    `bson:"customer_id" json:"customer_id"`
	CustomerEmail  string    `bson:"customer_email" json:"customer_email"`
	EventType      string    `bson:"event_type" json:"event_type"`
	Status         string    `bson:"status" json:"status"`
	Message        string    `bson:"message" json:"message"`
	RequestID      string    `bson:"request_id" json:"request_id"`
	Channel        string    `bson:"channel" json:"channel"`
	DeliveryStatus string    `bson:"delivery_status" json:"delivery_status"`
	CreatedAt      time.Time `bson:"created_at" json:"created_at"`
}

// AuditRepository defines NoSQL persistence operations for notification audit logs.
type AuditRepository interface {
	Insert(ctx context.Context, entry *AuditLog) error
	FindByOrderID(ctx context.Context, orderID string) ([]AuditLog, error)
}
