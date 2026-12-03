package service

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
)

type series struct {
	route  string
	method string
	status int
}

type requestMetrics struct {
	mu     sync.Mutex
	counts map[series]uint64
}

func (m *requestMetrics) record(route, method string, status int) {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch,
		http.MethodDelete, http.MethodOptions, http.MethodConnect, http.MethodTrace:
	default:
		method = "other"
	}
	key := series{route: route, method: method, status: status}
	m.mu.Lock()
	m.counts[key]++
	m.mu.Unlock()
}

func (m *requestMetrics) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/metrics" {
		reply(w, r, http.StatusNotFound, textContent, []byte("not found\n"))
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		reply(w, r, http.StatusMethodNotAllowed, textContent, []byte("method not allowed\n"))
		return
	}
	m.mu.Lock()
	lines := make([]string, 0, len(m.counts))
	for key, count := range m.counts {
		lines = append(lines, fmt.Sprintf("http_requests_total{route=%q,method=%q,status=%q} %d\n",
			key.route, key.method, fmt.Sprint(key.status), count))
	}
	m.mu.Unlock()
	slices.Sort(lines)
	const metadata = "# HELP http_requests_total Completed application HTTP requests.\n# TYPE http_requests_total counter\n"
	reply(w, r, http.StatusOK, "text/plain; version=0.0.4; charset=utf-8", []byte(metadata+strings.Join(lines, "")))
}
