package events

import "time"

const (
	// CommerceExchange is the main topic exchange for order lifecycle events.
	CommerceExchange = "commerce.events"
	// CommerceDLX is the dead-letter exchange for permanently failed events.
	CommerceDLX = "commerce.dlx"

	// NotificationQueue is consumed by notification-service.
	NotificationQueue = "notification.order_events"
	// NotificationDLQ stores messages that exhausted all consumer retries.
	NotificationDLQ = "notification.order_events.dlq"

	// OrderCreatedRoutingKey is published when a new order is persisted.
	OrderCreatedRoutingKey = "order.created"
	// OrderPaidRoutingKey is published when payment completes for an active order.
	OrderPaidRoutingKey = "order.paid"
	// OrderStatusUpdatedRoutingKey is published when an order changes status.
	OrderStatusUpdatedRoutingKey = "order.status_updated"
	// OrderExpiredRoutingKey is published when an unpaid order expires and stock is released.
	OrderExpiredRoutingKey = "order.expired"
	// OrderLatePaymentRefundRoutingKey is published when a payment arrives after expiration/cancellation.
	OrderLatePaymentRefundRoutingKey = "order.late_payment_refund"
)

// OrderEvent represents the JSON payload published to RabbitMQ for order events.
type OrderEvent struct {
	EventID         string    `json:"event_id"`
	EventType       string    `json:"event_type"`
	OrderID         string    `json:"order_id"`
	OrderNumber     string    `json:"order_number"`
	CustomerID      string    `json:"customer_id"`
	CustomerEmail   string    `json:"customer_email"`
	Status          string    `json:"status"`
	GrandTotalMinor int64     `json:"grand_total_minor"`
	Currency        string    `json:"currency"`
	Reason          string    `json:"reason,omitempty"`
	RequestID       string    `json:"request_id"`
	OccurredAt      time.Time `json:"occurred_at"`
}
