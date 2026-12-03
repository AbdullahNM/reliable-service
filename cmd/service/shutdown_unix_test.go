//go:build unix

package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"syscall"
	"testing"
	"time"

	"github.com/AbdullahNM/reliable-service/internal/service"
)

// Run the production lifecycle as a child process so the test can send a real
// SIGTERM, with a test-only HTTP handler that stays in flight until released.
func TestShutdownChild(t *testing.T) {
	mode := os.Getenv("SAFEAI_SHUTDOWN_TEST")
	if mode == "" {
		return
	}
	app := service.New("dev", 10, 20, 10, time.Minute)
	handler := http.NewServeMux()
	handler.Handle("/", app)
	handler.HandleFunc("GET /test/hold", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "8")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		if _, err := bufio.NewReader(os.Stdin).ReadByte(); err == nil {
			fmt.Fprint(w, "finished")
		}
	})
	appEndpoint := testEndpoint(t, handler)
	metricsEndpoint := testEndpoint(t, app.MetricsHandler())
	timeout := 2 * time.Second
	if mode == "forced" {
		timeout = 400 * time.Millisecond
	}
	fmt.Println(appEndpoint.Listener.Addr())
	if err := serve(config{drainDelay: 400 * time.Millisecond, shutdownTimeout: timeout}, app, appEndpoint, metricsEndpoint); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(0)
}

func TestSIGTERMDrainsAndFinishesInFlightRequest(t *testing.T) {
	client, url, release, cmd, done := startShutdownChild(t, "graceful")
	response, err := client.Get(url + "/test/hold")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	waitForProbe(t, client, url+"/readyz", http.StatusServiceUnavailable)
	waitForProbe(t, client, url+"/healthz", http.StatusOK)
	waitForProbe(t, client, url+"/healthz", 0)
	if _, err := release.Write([]byte("x")); err != nil {
		t.Fatalf("service exited before finishing its in-flight request: %v", err)
	}
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "finished" {
		t.Fatalf("in-flight request got %q, error %v", body, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("graceful child exit: %v", err)
	}
}

func TestSIGTERMForceClosesAfterDeadline(t *testing.T) {
	client, url, _, cmd, done := startShutdownChild(t, "forced")
	response, err := client.Get(url + "/test/hold")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()

	start := time.Now()
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	waitForProbe(t, client, url+"/readyz", http.StatusServiceUnavailable)
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 2 {
			t.Fatalf("expected a shutdown deadline error, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("child exceeded the shutdown deadline")
	}
	if elapsed := time.Since(start); elapsed < 750*time.Millisecond {
		t.Errorf("child exited before the drain and shutdown windows elapsed: %s", elapsed)
	}
	if _, err := io.ReadAll(response.Body); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Errorf("expected force-closed response, got %v", err)
	}
}

func testEndpoint(t *testing.T, handler http.Handler) endpoint {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return endpoint{Server: newHTTPServer(handler), Listener: listener}
}

func startShutdownChild(t *testing.T, mode string) (*http.Client, string, io.Writer, *exec.Cmd, <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	t.Cleanup(cancel)
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestShutdownChild$")
	cmd.Env = append(os.Environ(), "SAFEAI_SHUTDOWN_TEST="+mode, "GORACE=atexit_sleep_ms=0")
	cmd.Stderr = os.Stderr
	release, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	scanner := bufio.NewScanner(stdout)
	if !scanner.Scan() {
		_ = cmd.Wait()
		t.Fatalf("child did not announce its address: %v", scanner.Err())
	}
	url := "http://" + scanner.Text()
	done := make(chan error, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		for scanner.Scan() {
		}
		done <- cmd.Wait()
	}()
	t.Cleanup(func() {
		cancel()
		<-stopped
	})
	client := &http.Client{Timeout: 5 * time.Second}
	t.Cleanup(client.CloseIdleConnections)
	waitForProbe(t, client, url+"/readyz", http.StatusOK)
	return client, url, release, cmd, done
}

func waitForProbe(t *testing.T, client *http.Client, url string, want int) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		got := 0
		if response, err := client.Get(url); err == nil {
			_, _ = io.Copy(io.Discard, response.Body)
			_ = response.Body.Close()
			got = response.StatusCode
		}
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("probe %s got %d, want %d", url, got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
