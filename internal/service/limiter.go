package service

import (
	"context"
	"math"
	"sync"
	"time"
)

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

type limiter struct {
	mu         sync.Mutex
	clients    map[string]bucket
	rate       float64
	burst      float64
	maxClients int
	idleTTL    time.Duration
}

func newLimiter(rate float64, burst, maxClients int, idleTTL time.Duration) *limiter {
	return &limiter{
		clients: make(map[string]bucket),
		rate:    rate, burst: float64(burst),
		maxClients: maxClients, idleTTL: idleTTL,
	}
}

// retryAfter consumes one token when available and returns how long a caller
// should wait otherwise. A rejected newcomer cannot displace an active client.
func (l *limiter) retryAfter(client string, now time.Time) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()

	state, exists := l.clients[client]
	if !exists {
		if len(l.clients) >= l.maxClients {
			return l.idleTTL
		}
		state = bucket{tokens: l.burst, lastSeen: now}
	}
	// Calls can acquire the mutex in a different order from their timestamps.
	if now.After(state.lastSeen) {
		state.tokens = math.Min(l.burst, state.tokens+now.Sub(state.lastSeen).Seconds()*l.rate)
		state.lastSeen = now
	}
	if state.tokens >= 1 {
		state.tokens--
		l.clients[client] = state
		return 0
	}
	l.clients[client] = state
	return time.Duration(math.Ceil((1 - state.tokens) * float64(time.Second) / l.rate))
}

func (l *limiter) evictIdle(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for client, state := range l.clients {
		if now.Sub(state.lastSeen) >= l.idleTTL {
			delete(l.clients, client)
		}
	}
}

func (l *limiter) cleanup(ctx context.Context) {
	ticker := time.NewTicker(max(time.Nanosecond, min(l.idleTTL/2, 30*time.Second)))
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			l.evictIdle(time.Now())
		}
	}
}
