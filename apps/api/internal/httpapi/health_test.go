package httpapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

type fakePinger struct {
	err error
}

func (p fakePinger) PingContext(context.Context) error {
	return p.err
}

func TestHealthEndpointReportsHealthyDatabase(t *testing.T) {
	app := fiber.New()
	app.Get("/health", healthHandler(fakePinger{}))

	resp, err := app.Test(httptest.NewRequest("GET", "/health", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestHealthEndpointReportsUnavailableDatabase(t *testing.T) {
	app := fiber.New()
	app.Get("/health", healthHandler(fakePinger{err: errors.New("db down")}))

	resp, err := app.Test(httptest.NewRequest("GET", "/health", nil))
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 503 {
		t.Fatalf("expected 503, got %d", resp.StatusCode)
	}
}

func TestUnknownRouteAndFailureLogging(t *testing.T) {
	var logs bytes.Buffer
	app := fiber.New(fiber.Config{ErrorHandler: apiErrorHandler})
	app.Use(requestLogger(slog.New(slog.NewJSONHandler(&logs, nil))))
	resp, err := app.Test(httptest.NewRequest("GET", "/healthz", nil))
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 404 || string(body) != `{"error":{"code":"NOT_FOUND","message":"Not found"}}` {
		t.Fatalf("got %d %s", resp.StatusCode, body)
	}
	if !strings.Contains(logs.String(), `"status":404`) {
		t.Fatalf("wrong log: %s", logs.String())
	}
}
