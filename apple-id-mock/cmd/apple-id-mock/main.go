package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	appleidmock "github.com/meoyawn/mock-servers/apple-id-mock"
)

const readHeaderTimeout = 5 * time.Second

func main() {
	config := appleidmock.DefaultConfig()
	if clients := os.Getenv("APPLE_ID_MOCK_CLIENT_IDS"); clients != "" {
		config.ClientIDs = strings.Split(clients, ",")
	}
	if team := os.Getenv("APPLE_ID_MOCK_TEAM_ID"); team != "" {
		config.TeamID = team
	}
	handler, err := appleidmock.New(config)
	if err != nil {
		slog.Error("configure Apple ID mock", "error", err)
		os.Exit(1)
	}
	address := envOrDefault("APPLE_ID_MOCK_ADDR", "127.0.0.1:8081")
	server := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: readHeaderTimeout}
	slog.Info("Apple ID mock listening", "address", address)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("Apple ID mock stopped", "error", fmt.Errorf("serve on %q: %w", address, err))
		os.Exit(1)
	}
}

func envOrDefault(name string, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}
