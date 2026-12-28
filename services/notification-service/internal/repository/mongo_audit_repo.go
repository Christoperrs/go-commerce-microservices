package repository

import (
	"context"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/services/notification-service/internal/domain"
)

const auditCollectionName = "audit_logs"

// ConnectMongo connects to MongoDB with retry logic and verifies readiness via Ping.
func ConnectMongo(ctx context.Context, uri string, log *zap.Logger) (*mongo.Client, error) {
	var lastErr error
	backoff := time.Second

	for attempt := 1; attempt <= 10; attempt++ {
		connCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		client, err := mongo.Connect(connCtx, options.Client().ApplyURI(uri))
		if err == nil {
			if pingErr := client.Ping(connCtx, nil); pingErr == nil {
				cancel()
				log.Info("connected to mongodb", zap.Int("attempt", attempt))
				return client, nil
			} else {
				lastErr = pingErr
				_ = client.Disconnect(context.Background())
			}
		} else {
			lastErr = err
		}
		cancel()

		log.Warn("mongodb connection failed, retrying",
			zap.Int("attempt", attempt),
			zap.Duration("backoff", backoff),
			zap.Error(lastErr),
		)

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("mongodb connect cancelled: %w", ctx.Err())
		case <-time.After(backoff):
		}

		if backoff < 10*time.Second {
			backoff *= 2
		}
	}

	return nil, fmt.Errorf("connect mongodb after retries: %w", lastErr)
}

// MongoAuditRepository persists notification audit events in MongoDB.
type MongoAuditRepository struct {
	col *mongo.Collection
}

// NewMongoAuditRepository constructs a repository bound to the audit_logs collection.
func NewMongoAuditRepository(db *mongo.Database) *MongoAuditRepository {
	return &MongoAuditRepository{
		col: db.Collection(auditCollectionName),
	}
}

// EnsureIndexes creates the compound index supporting fast order audit timeline queries.
func (r *MongoAuditRepository) EnsureIndexes(ctx context.Context) error {
	idxModel := mongo.IndexModel{
		Keys: bson.D{
			{Key: "order_id", Value: 1},
			{Key: "created_at", Value: -1},
		},
	}
	if _, err := r.col.Indexes().CreateOne(ctx, idxModel); err != nil {
		return fmt.Errorf("create audit_logs index: %w", err)
	}
	return nil
}

// Insert writes a new AuditLog document into MongoDB.
func (r *MongoAuditRepository) Insert(ctx context.Context, entry *domain.AuditLog) error {
	if _, err := r.col.InsertOne(ctx, entry); err != nil {
		return fmt.Errorf("insert audit log: %w", err)
	}
	return nil
}

// FindByOrderID returns all audit logs for an order ordered newest-first.
func (r *MongoAuditRepository) FindByOrderID(ctx context.Context, orderID string) ([]domain.AuditLog, error) {
	opts := options.Find().SetSort(bson.D{{Key: "created_at", Value: -1}})
	cursor, err := r.col.Find(ctx, bson.M{"order_id": orderID}, opts)
	if err != nil {
		return nil, fmt.Errorf("find audit logs for order %s: %w", orderID, err)
	}
	defer func() { _ = cursor.Close(ctx) }()

	var results []domain.AuditLog
	if err := cursor.All(ctx, &results); err != nil {
		return nil, fmt.Errorf("decode audit logs: %w", err)
	}
	if results == nil {
		results = []domain.AuditLog{}
	}
	return results, nil
}
