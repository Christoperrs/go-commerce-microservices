package publisher

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/portfolio/go-commerce-microservices/pkg/events"
)

// RabbitMQPublisher publishes serialized outbox events to RabbitMQ.
// Because amqp.Channel is not concurrency-safe, publishes are serialized with a mutex.
type RabbitMQPublisher struct {
	mu sync.Mutex
	ch *amqp.Channel
}

func NewRabbitMQPublisher(ch *amqp.Channel) *RabbitMQPublisher {
	return &RabbitMQPublisher{ch: ch}
}

// PublishRaw publishes a pre-serialized JSON event payload from the transactional outbox.
func (p *RabbitMQPublisher) PublishRaw(ctx context.Context, routingKey string, payload []byte, requestID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	err := p.ch.PublishWithContext(
		ctx,
		events.CommerceExchange,
		routingKey,
		false, // mandatory
		false, // immediate
		amqp.Publishing{
			ContentType:  "application/json",
			DeliveryMode: amqp.Persistent,
			MessageId:    uuid.NewString(),
			Timestamp:    time.Now().UTC(),
			Headers: amqp.Table{
				"x-request-id": requestID,
			},
			Body: payload,
		},
	)
	if err != nil {
		return fmt.Errorf("publish %s: %w", routingKey, err)
	}
	return nil
}
