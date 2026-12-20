//go:build integration

// Package testconfig reads only the dependencies needed by each integration test.
package testconfig

import (
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
)

func DatabaseURL(t testing.TB) string {
	t.Helper()
	dsn := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL must point to a PostgreSQL database for integration tests")
	}
	return dsn
}

func Brokers(t testing.TB) []string {
	t.Helper()
	addresses := strings.Split(os.Getenv("BROKER_BROKERS"), ",")
	for i, addr := range addresses {
		addr = strings.TrimSpace(addr)
		host, port, err := net.SplitHostPort(addr)
		n, parseErr := strconv.ParseUint(port, 10, 16)
		if err != nil || host == "" || parseErr != nil || n == 0 {
			t.Fatalf("BROKER_BROKERS must contain comma-separated host:port addresses, invalid entry %d", i+1)
		}
		addresses[i] = addr
	}
	return addresses
}

type CommandConfig struct {
	DatabaseURL  string
	Brokers      []string
	DemoTrace    bool
	OTELProtocol string
}

func LoadCommands(t testing.TB) CommandConfig {
	t.Helper()
	cfg := CommandConfig{
		DatabaseURL:  DatabaseURL(t),
		Brokers:      Brokers(t),
		OTELProtocol: os.Getenv("OTEL_EXPORTER_OTLP_PROTOCOL"),
	}
	switch os.Getenv("TRIPGO_DEMO_TRACE") {
	case "", "0":
	case "1":
		cfg.DemoTrace = true
	default:
		t.Fatal("TRIPGO_DEMO_TRACE must be 0 or 1")
	}
	if cfg.DemoTrace && cfg.OTELProtocol != "grpc" && cfg.OTELProtocol != "http/protobuf" {
		t.Fatal("OTEL_EXPORTER_OTLP_PROTOCOL must be grpc or http/protobuf when TRIPGO_DEMO_TRACE=1")
	}
	return cfg
}
