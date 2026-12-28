package rabbitmq

import (
	"context"
	"fmt"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/pkg/events"
)

// ConnectWithRetry dials RabbitMQ with exponential backoff until connected or
// the retry budget / context deadline is exhausted.
func ConnectWithRetry(ctx context.Context, url string, maxRetries int, log *zap.Logger) (*amqp.Connection, error) {
	if maxRetries <= 0 {
		maxRetries = 10
	}

	var lastErr error
	backoff := time.Second

	for attempt := 1; attempt <= maxRetries; attempt++ {
		conn, err := amqp.Dial(url)
		if err == nil {
			log.Info("connected to rabbitmq", zap.Int("attempt", attempt))
			return conn, nil
		}

		lastErr = err
		log.Warn("rabbitmq connection failed, retrying",
			zap.Int("attempt", attempt),
			zap.Duration("backoff", backoff),
			zap.Error(err),
		)

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("rabbitmq connect cancelled: %w", ctx.Err())
		case <-time.After(backoff):
		}

		if backoff < 10*time.Second {
			backoff *= 2
		}
	}

	return nil, fmt.Errorf("connect rabbitmq after %d attempts: %w", maxRetries, lastErr)
}

// SetupTopology idempotently declares exchanges, dead-letter queue, main queue,
// and bindings for order lifecycle events.
func SetupTopology(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(
		events.CommerceExchange,
		"topic",
		true,  // durable
		false, // auto-deleted
		false, // internal
		false, // no-wait
		nil,
	); err != nil {
		return fmt.Errorf("declare exchange %s: %w", events.CommerceExchange, err)
	}

	if err := ch.ExchangeDeclare(
		events.CommerceDLX,
		"fanout",
		true,
		false,
		false,
		false,
		nil,
	); err != nil {
		return fmt.Errorf("declare dlx %s: %w", events.CommerceDLX, err)
	}

	if _, err := ch.QueueDeclare(
		events.NotificationDLQ,
		true,
		false,
		false,
		false,
		nil,
	); err != nil {
		return fmt.Errorf("declare dlq %s: %w", events.NotificationDLQ, err)
	}

	if err := ch.QueueBind(
		events.NotificationDLQ,
		"",
		events.CommerceDLX,
		false,
		nil,
	); err != nil {
		return fmt.Errorf("bind dlq %s: %w", events.NotificationDLQ, err)
	}

	args := amqp.Table{
		"x-dead-letter-exchange": events.CommerceDLX,
	}
	if _, err := ch.QueueDeclare(
		events.NotificationQueue,
		true,
		false,
		false,
		false,
		args,
	); err != nil {
		return fmt.Errorf("declare queue %s: %w", events.NotificationQueue, err)
	}

	if err := ch.QueueBind(
		events.NotificationQueue,
		"order.*",
		events.CommerceExchange,
		false,
		nil,
	); err != nil {
		return fmt.Errorf("bind queue %s: %w", events.NotificationQueue, err)
	}

	return nil
}
