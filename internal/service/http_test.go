package service

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

const helloPath = "/api/v1/hello"

func TestRoutesAndReadiness(t *testing.T) {
	app := New("test-version", 1, 1, 10, time.Minute)
	home := call(app, http.MethodGet, "/")
	if home.Code != http.StatusOK {
		t.Fatalf("home returned %d", home.Code)
	}
	for _, path := range []string{"/healthz", "/readyz", helloPath} {
		if !strings.Contains(home.Body.String(), `href="`+path+`"`) {
			t.Errorf("home page does not link to %s", path)
		}
	}
	app.SetDraining()
	head := call(app, http.MethodHead, "/healthz")
	if head.Code != http.StatusOK || head.Body.Len() != 0 {
		t.Errorf("HEAD /healthz got %d with body %q", head.Code, head.Body)
	}
	for _, check := range []struct {
		method string
		path   string
		want   int
	}{
		{http.MethodGet, "/healthz", http.StatusOK},
		{http.MethodGet, "/readyz", http.StatusServiceUnavailable},
		{http.MethodPost, "/readyz", http.StatusMethodNotAllowed},
		{http.MethodPost, helloPath, http.StatusMethodNotAllowed},
		{http.MethodGet, "/missing", http.StatusNotFound},
		{http.MethodGet, "/metrics", http.StatusNotFound},
	} {
		if response := call(app, check.method, check.path); response.Code != check.want {
			t.Errorf("%s %s got %d, want %d", check.method, check.path, response.Code, check.want)
		}
	}
}

func TestGreetingCounterIsConcurrentAndReplicaLocal(t *testing.T) {
	const requests = 64
	app := New("rollout-v2", 1, requests, 10, time.Minute)
	var workers sync.WaitGroup
	counts := make(chan uint64, requests)
	for range requests {
		workers.Go(func() {
			if body, ok := readGreeting(t, call(app, http.MethodGet, helloPath)); ok {
				if body.Version != "rollout-v2" || body.Message == "" {
					t.Errorf("unexpected greeting %#v", body)
				}
				counts <- body.RequestCount
			}
		})
	}
	workers.Wait()
	close(counts)
	seen := map[uint64]bool{}
	for count := range counts {
		if seen[count] || count == 0 || count > requests {
			t.Errorf("unexpected request count %d", count)
		}
		seen[count] = true
	}
	if len(seen) != requests {
		t.Errorf("got %d unique counts, want %d", len(seen), requests)
	}
	next := New("rollout-v2", 1, requests, 10, time.Minute)
	if body, ok := readGreeting(t, call(next, http.MethodGet, helloPath)); ok && body.RequestCount != 1 {
		t.Errorf("new replica started its counter at %d, want 1", body.RequestCount)
	}
}

func TestMetricsCountResponsesAndBoundLabels(t *testing.T) {
	app := New("dev", 0.01, 1, 10, time.Minute)
	metrics := app.MetricsHandler()
	initial := call(metrics, http.MethodGet, "/metrics")
	if initial.Code != http.StatusOK || !strings.Contains(initial.Header().Get("Content-Type"), "version=0.0.4") {
		t.Fatalf("unexpected metrics response %d %s", initial.Code, initial.Header())
	}
	if !strings.Contains(initial.Body.String(), "# TYPE http_requests_total counter") || strings.Contains(initial.Body.String(), "http_requests_total{") {
		t.Fatalf("unexpected initial metrics %s", initial.Body.String())
	}
	if response := call(app, http.MethodGet, helloPath); response.Code != http.StatusOK {
		t.Fatalf("first request got %d", response.Code)
	}
	spoofed := httptest.NewRequest(http.MethodGet, helloPath, nil)
	spoofed.RemoteAddr = "[::ffff:192.0.2.1]:9001"
	spoofed.Header.Set("CF-Connecting-IP", "192.0.2.9")
	spoofed.Header.Set("X-Forwarded-For", "192.0.2.8")
	throttled := httptest.NewRecorder()
	app.ServeHTTP(throttled, spoofed)
	if throttled.Code != http.StatusTooManyRequests || throttled.Header().Get("Retry-After") != "100" {
		t.Fatalf("second request got %d with Retry-After %q", throttled.Code, throttled.Header().Get("Retry-After"))
	}
	otherClient := httptest.NewRequest(http.MethodGet, helloPath, nil)
	otherClient.RemoteAddr = "[2001:db8::a]:10000"
	unthrottled := httptest.NewRecorder()
	app.ServeHTTP(unthrottled, otherClient)
	if unthrottled.Code != http.StatusOK {
		t.Fatalf("independent client got %d", unthrottled.Code)
	}
	if live := call(app, http.MethodGet, "/healthz"); live.Code != http.StatusOK {
		t.Fatalf("probe used up limit, got %d", live.Code)
	}
	call(app, http.MethodGet, "/readyz")
	call(app, "UNRECOGNIZED", "/user-supplied-label")
	measured := call(metrics, http.MethodGet, "/metrics").Body.String()
	for _, line := range []string{
		`http_requests_total{route="/api/v1/hello",method="GET",status="200"} 2`,
		`http_requests_total{route="/api/v1/hello",method="GET",status="429"} 1`,
		`http_requests_total{route="other",method="other",status="404"} 1`,
	} {
		if !strings.Contains(measured, line+"\n") {
			t.Errorf("missing metrics line %q in %s", line, measured)
		}
	}
	if strings.Count(measured, "http_requests_total{") != 3 {
		t.Errorf("probes, scrapes or arbitrary values produced unexpected series: %s", measured)
	}
	if repeated := call(metrics, http.MethodGet, "/metrics").Body.String(); repeated != measured {
		t.Errorf("scrape changed metrics from %q to %q", measured, repeated)
	}
}

func TestConcurrencyRejectionLeavesProbesAvailable(t *testing.T) {
	const limit = 128
	app := New("dev", 1, limit+1, 10, time.Minute)
	entered := make(chan struct{}, limit)
	release := make(chan struct{})
	var workers sync.WaitGroup
	defer workers.Wait()
	defer close(release)
	for range limit {
		workers.Go(func() {
			writer := &holdingWriter{httptest.NewRecorder(), entered, release}
			app.ServeHTTP(writer, httptest.NewRequest(http.MethodGet, helloPath, nil))
			if writer.Code != http.StatusOK {
				t.Errorf("accepted worker returned %d", writer.Code)
			}
		})
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	for range limit {
		select {
		case <-entered:
		case <-deadline.C:
			t.Fatal("expected all workers under the concurrency limit to enter")
		}
	}
	if response := call(app, http.MethodGet, helloPath); response.Code != http.StatusServiceUnavailable {
		t.Errorf("overloaded greeting returned %d", response.Code)
	}
	if response := call(app, http.MethodGet, "/readyz"); response.Code != http.StatusOK {
		t.Errorf("probe while overloaded returned %d", response.Code)
	}
	if measured := call(app.MetricsHandler(), http.MethodGet, "/metrics").Body.String(); !strings.Contains(measured, `http_requests_total{route="/api/v1/hello",method="GET",status="503"} 1`) {
		t.Errorf("overload metric missing from %s", measured)
	}
}

type holdingWriter struct {
	*httptest.ResponseRecorder
	entered chan<- struct{}
	release <-chan struct{}
}

func (w *holdingWriter) Write(body []byte) (int, error) {
	if w.Code == http.StatusOK {
		w.entered <- struct{}{}
		<-w.release
	}
	return w.ResponseRecorder.Write(body)
}

func call(handler http.Handler, method, path string) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, httptest.NewRequest(method, path, nil))
	return response
}

func readGreeting(t *testing.T, response *httptest.ResponseRecorder) (greeting, bool) {
	t.Helper()
	if response.Code != http.StatusOK || response.Header().Get("Content-Type") != "application/json" {
		t.Errorf("unexpected greeting response %d %v: %s", response.Code, response.Header(), response.Body)
		return greeting{}, false
	}
	var body greeting
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Errorf("decode greeting: %v", err)
		return greeting{}, false
	}
	return body, true
}
