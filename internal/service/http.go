package service

import (
	"context"
	"encoding/json"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"sync/atomic"
	"time"
)

const (
	greetingPath = "/api/v1/hello"
	textContent  = "text/plain; charset=utf-8"
	homePage     = `<!doctype html><html lang="en"><meta charset="utf-8"><title>HTTP service</title>
<h1>HTTP service</h1><ul>
<li><a href="/api/v1/hello">Greeting</a></li>
<li><a href="/healthz">Liveness</a></li>
<li><a href="/readyz">Readiness</a></li>
</ul></html>
`
)

type greeting struct {
	Message      string `json:"message"`
	RequestCount uint64 `json:"request_count"`
	Version      string `json:"version"`
}

type App struct {
	version  string
	draining atomic.Bool
	requests atomic.Uint64
	active   chan struct{}
	limiter  *limiter
	metrics  requestMetrics
}

func New(version string, rate float64, burst, maxClients int, idleTTL time.Duration) *App {
	return &App{
		version: version,
		active:  make(chan struct{}, 128),
		limiter: newLimiter(rate, burst, maxClients, idleTTL),
		metrics: requestMetrics{counts: make(map[series]uint64)},
	}
}

func (a *App) SetDraining() { a.draining.Store(true) }

func (a *App) Cleanup(ctx context.Context) { a.limiter.cleanup(ctx) }

func (a *App) MetricsHandler() http.Handler { return &a.metrics }

func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/healthz":
		probe(w, r, true)
		return
	case "/readyz":
		probe(w, r, !a.draining.Load())
		return
	}

	route := r.URL.Path
	status := http.StatusOK
	switch route {
	case "/", greetingPath:
		defer func() { a.metrics.record(route, r.Method, status) }()
	default:
		reply(w, r, http.StatusNotFound, textContent, []byte("not found\n"))
		a.metrics.record("other", r.Method, http.StatusNotFound)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		status = methodNotAllowed(w, r)
		return
	}
	select {
	case a.active <- struct{}{}:
		defer func() { <-a.active }()
	default:
		status = http.StatusServiceUnavailable
		w.Header().Set("Retry-After", "1")
		reply(w, r, status, textContent, []byte("service busy\n"))
		return
	}
	if wait := a.limiter.retryAfter(socketIP(r.RemoteAddr), time.Now()); wait > 0 {
		status = http.StatusTooManyRequests
		w.Header().Set("Retry-After", strconv.FormatFloat(math.Ceil(wait.Seconds()), 'f', 0, 64))
		reply(w, r, status, textContent, []byte("too many requests\n"))
		return
	}

	if route == "/" {
		reply(w, r, status, "text/html; charset=utf-8", []byte(homePage))
		return
	}
	// All greeting fields are JSON primitives, which Marshal always supports.
	body, _ := json.Marshal(greeting{
		Message: "Hello, world!", RequestCount: a.requests.Add(1), Version: a.version,
	})
	reply(w, r, status, "application/json", append(body, '\n'))
}

func socketIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil {
		if ip, err := netip.ParseAddr(host); err == nil {
			return ip.Unmap().String()
		}
	}
	return "unknown"
}

func probe(w http.ResponseWriter, r *http.Request, healthy bool) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		methodNotAllowed(w, r)
		return
	}
	if healthy {
		reply(w, r, http.StatusOK, textContent, []byte("ok\n"))
		return
	}
	reply(w, r, http.StatusServiceUnavailable, textContent, []byte("draining\n"))
}

func methodNotAllowed(w http.ResponseWriter, r *http.Request) int {
	w.Header().Set("Allow", "GET, HEAD")
	reply(w, r, http.StatusMethodNotAllowed, textContent, []byte("method not allowed\n"))
	return http.StatusMethodNotAllowed
}

func reply(w http.ResponseWriter, r *http.Request, status int, contentType string, body []byte) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}
