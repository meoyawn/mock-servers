// Command podcast-host-mock serves the podcast host mock on
// PODCAST_HOST_MOCK_ADDRESS (default 127.0.0.1:8798) until it's stopped.
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	podcasthostmock "github.com/meoyawn/mock-servers/podcast-host-mock"
)

const shutdownTimeout = 5 * time.Second

func main() {
	if err := run(); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	address := os.Getenv("PODCAST_HOST_MOCK_ADDRESS")
	if address == "" {
		address = "127.0.0.1:8798"
	}
	server, err := podcasthostmock.NewServer(address)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- server.ListenAndServe() }()
	select {
	case err := <-done:
		return fmt.Errorf("serve the podcast host mock: %w", err)
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		_ = server.Shutdown(shutdown)
		if err := <-done; !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	}
}
