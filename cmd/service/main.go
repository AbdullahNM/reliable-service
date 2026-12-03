package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/AbdullahNM/reliable-service/internal/service"
)

type endpoint struct {
	*http.Server
	net.Listener
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		slog.Error("service exited", "error", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) > 0 {
		if len(args) == 1 && args[0] == "healthcheck" {
			return healthcheck(env("APP_ADDR", ":8080"))
		}
		return errors.New("usage: service [healthcheck]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	appListener, err := net.Listen("tcp", cfg.appAddr)
	if err != nil {
		return fmt.Errorf("listen for application: %w", err)
	}
	defer appListener.Close()
	metricsListener, err := net.Listen("tcp", cfg.metricsAddr)
	if err != nil {
		return fmt.Errorf("listen for metrics: %w", err)
	}
	defer metricsListener.Close()

	app := service.New(cfg.version, cfg.rate, cfg.burst, cfg.maxClients, cfg.idleTTL)
	return serve(cfg, app,
		endpoint{Server: newHTTPServer(app), Listener: appListener},
		endpoint{Server: newHTTPServer(app.MetricsHandler()), Listener: metricsListener},
	)
}

func newHTTPServer(handler http.Handler) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 2 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}
}

func serve(cfg config, app *service.App, application, metrics endpoint) error {
	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	cleanupCtx, cancelCleanup := context.WithCancel(context.Background())
	cleanupDone := make(chan struct{})
	go func() {
		defer close(cleanupDone)
		app.Cleanup(cleanupCtx)
	}()
	defer func() {
		cancelCleanup()
		<-cleanupDone
	}()

	results := make(chan error, 2)
	for _, current := range []endpoint{application, metrics} {
		go func() {
			err := current.Server.Serve(current.Listener)
			if errors.Is(err, http.ErrServerClosed) {
				err = nil
			}
			results <- err
		}()
	}
	slog.Info("service started", "application", application.Listener.Addr(), "metrics", metrics.Listener.Addr(), "version", cfg.version)

	var serveErr error
	remaining := 2
	select {
	case <-signalCtx.Done():
		app.SetDraining()
		slog.Info("draining", "delay", cfg.drainDelay)
		time.Sleep(cfg.drainDelay)
	case serveErr = <-results:
		remaining--
		app.SetDraining()
	}

	// The signal context is already cancelled. Give in-flight requests their
	// own deadline, shared by both listeners.
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), cfg.shutdownTimeout)
	defer cancelShutdown()
	shutdownResults := make(chan error, 2)
	for _, current := range []endpoint{application, metrics} {
		go func() {
			err := current.Shutdown(shutdownCtx)
			if err != nil {
				err = errors.Join(err, current.Server.Close())
			}
			shutdownResults <- err
		}()
	}
	shutdownErr := errors.Join(<-shutdownResults, <-shutdownResults)
	for range remaining {
		serveErr = errors.Join(serveErr, <-results)
	}
	if shutdownErr == nil && serveErr == nil {
		slog.Info("shutdown complete")
	}
	return errors.Join(serveErr, shutdownErr)
}

func healthcheck(appAddr string) error {
	host, port, err := net.SplitHostPort(appAddr)
	if err != nil {
		return fmt.Errorf("healthcheck address: %w", err)
	}
	switch host {
	case "", "0.0.0.0":
		host = "127.0.0.1"
	case "::":
		host = "::1"
	}
	client := http.Client{
		Timeout:   2 * time.Second,
		Transport: &http.Transport{},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer client.CloseIdleConnections()
	response, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return fmt.Errorf("healthcheck request: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("healthcheck returned HTTP %d", response.StatusCode)
	}
	return nil
}
