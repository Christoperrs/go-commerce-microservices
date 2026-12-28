package logger

import (
	"net"
	"sync"
	"time"
)

const (
	logstashBufferSize = 1024
	logstashDialTimout = 2 * time.Second
	logstashWriteTimot = 2 * time.Second
	logstashRetryDelay = 3 * time.Second
)

// LogstashWriter asynchronously streams newline-delimited JSON log entries to
// Logstash over TCP. It is non-blocking: when the buffer is full or Logstash is
// unreachable, entries are dropped rather than stalling application goroutines.
type LogstashWriter struct {
	addr   string
	ch     chan []byte
	done   chan struct{}
	wg     sync.WaitGroup
	once   sync.Once
	mu     sync.RWMutex
	closed bool
}

// NewLogstashWriter creates and starts a background TCP writer goroutine.
func NewLogstashWriter(addr string) *LogstashWriter {
	w := &LogstashWriter{
		addr: addr,
		ch:   make(chan []byte, logstashBufferSize),
		done: make(chan struct{}),
	}
	w.wg.Add(1)
	go w.run()
	return w
}

// Write enqueues a copy of p for async delivery to Logstash.
func (w *LogstashWriter) Write(p []byte) (int, error) {
	w.mu.RLock()
	if w.closed {
		w.mu.RUnlock()
		return len(p), nil
	}

	payload := make([]byte, len(p))
	copy(payload, p)

	select {
	case w.ch <- payload:
	default:
		// Drop log entry when buffer is full to keep hot paths non-blocking.
	}
	w.mu.RUnlock()

	return len(p), nil
}

// Sync satisfies zapcore.WriteSyncer.
func (w *LogstashWriter) Sync() error {
	return nil
}

// Close stops accepting new entries and waits for the background goroutine to exit.
func (w *LogstashWriter) Close() {
	w.once.Do(func() {
		w.mu.Lock()
		w.closed = true
		close(w.done)
		w.mu.Unlock()
		w.wg.Wait()
	})
}

func (w *LogstashWriter) run() {
	defer w.wg.Done()

	var conn net.Conn
	defer func() {
		if conn != nil {
			_ = conn.Close()
		}
	}()

	for {
		select {
		case <-w.done:
			return
		case entry := <-w.ch:
			if conn == nil {
				dialer := net.Dialer{Timeout: logstashDialTimout}
				c, err := dialer.Dial("tcp", w.addr)
				if err != nil {
					select {
					case <-w.done:
						return
					case <-time.After(logstashRetryDelay):
					}
					continue
				}
				conn = c
			}

			_ = conn.SetWriteDeadline(time.Now().Add(logstashWriteTimot))
			if _, err := conn.Write(entry); err != nil {
				_ = conn.Close()
				conn = nil
			}
		}
	}
}
