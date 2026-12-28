package worker_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/portfolio/go-commerce-microservices/services/notification-service/internal/worker"
)

func TestPool_ConcurrentProcessingAndAck(t *testing.T) {
	var processed atomic.Int32
	var acked atomic.Int32

	pool := worker.NewPool(worker.PoolConfig{
		WorkerCount: 4,
		MaxRetries:  2,
		QueueSize:   16,
		BaseBackoff: 5 * time.Millisecond,
	}, func(_ context.Context, _ worker.Job) error {
		time.Sleep(10 * time.Millisecond)
		processed.Add(1)
		return nil
	}, zap.NewNop())

	ctx := context.Background()
	pool.Start(ctx)

	const totalJobs = 12
	for i := 0; i < totalJobs; i++ {
		err := pool.Submit(ctx, worker.Job{
			ID:      "job",
			Payload: []byte(`{}`),
			Ack: func() error {
				acked.Add(1)
				return nil
			},
			Nack: func(_ bool) error {
				t.Errorf("unexpected nack")
				return nil
			},
		})
		if err != nil {
			t.Fatalf("submit failed: %v", err)
		}
	}

	pool.Shutdown()

	if processed.Load() != totalJobs {
		t.Errorf("expected %d processed jobs, got %d", totalJobs, processed.Load())
	}
	if acked.Load() != totalJobs {
		t.Errorf("expected %d acked jobs, got %d", totalJobs, acked.Load())
	}
}

func TestPool_RetryThenSucceed(t *testing.T) {
	var attempts atomic.Int32
	var acked atomic.Bool

	pool := worker.NewPool(worker.PoolConfig{
		WorkerCount: 1,
		MaxRetries:  3,
		QueueSize:   4,
		BaseBackoff: 5 * time.Millisecond,
	}, func(_ context.Context, _ worker.Job) error {
		if attempts.Add(1) < 3 {
			return errors.New("temporary failure")
		}
		return nil
	}, zap.NewNop())

	ctx := context.Background()
	pool.Start(ctx)

	_ = pool.Submit(ctx, worker.Job{
		ID:  "retry-job",
		Ack: func() error { acked.Store(true); return nil },
		Nack: func(_ bool) error {
			t.Errorf("job should have succeeded on 3rd attempt")
			return nil
		},
	})

	pool.Shutdown()

	if attempts.Load() != 3 {
		t.Errorf("expected 3 attempts, got %d", attempts.Load())
	}
	if !acked.Load() {
		t.Errorf("expected job to be acked")
	}
}

func TestPool_ExhaustedRetriesNacksToDLQ(t *testing.T) {
	var nacked atomic.Bool
	var requeueFlag atomic.Bool

	pool := worker.NewPool(worker.PoolConfig{
		WorkerCount: 1,
		MaxRetries:  2,
		QueueSize:   4,
		BaseBackoff: 5 * time.Millisecond,
	}, func(_ context.Context, _ worker.Job) error {
		return errors.New("permanent failure")
	}, zap.NewNop())

	ctx := context.Background()
	pool.Start(ctx)

	_ = pool.Submit(ctx, worker.Job{
		ID: "poison-job",
		Ack: func() error {
			t.Errorf("poison job must not be acked")
			return nil
		},
		Nack: func(requeue bool) error {
			requeueFlag.Store(requeue)
			nacked.Store(true)
			return nil
		},
	})

	pool.Shutdown()

	if !nacked.Load() {
		t.Errorf("expected job to be nacked")
	}
	if requeueFlag.Load() {
		t.Errorf("expected requeue=false so RabbitMQ routes to DLQ")
	}
}
