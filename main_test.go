package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeRoute(t *testing.T) {
	if route := normalizeRoute("/v1/catalog/products/prod_headphones"); route != "/v1/catalog/products/:productId" {
		t.Fatalf("unexpected route: %s", route)
	}
	if route := normalizeRoute("/v1/orders/ord_mock_002"); route != "/v1/orders/:orderId" {
		t.Fatalf("unexpected route: %s", route)
	}
	if route := normalizeRoute("/v1/reservations/rsv_mock_002/confirm"); route != "/v1/reservations/:reservationId" {
		t.Fatalf("unexpected route: %s", route)
	}
}

func TestWriteJSON(t *testing.T) {
	recorder := httptest.NewRecorder()
	writeJSON(recorder, http.StatusCreated, map[string]string{"status": "accepted"})
	if recorder.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d", recorder.Code)
	}
	var payload map[string]string
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("invalid json response: %v", err)
	}
	if payload["status"] != "accepted" {
		t.Fatalf("expected accepted, got %q", payload["status"])
	}
}

func TestGetPortFallback(t *testing.T) {
	t.Setenv("PORT", "invalid")
	if port := getPort(); port != 3006 {
		t.Fatalf("expected fallback port 3006, got %d", port)
	}
}

func TestMustEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://demo")
	value, err := mustEnv("DATABASE_URL")
	if err != nil {
		t.Fatalf("expected env value, got error: %v", err)
	}
	if value != "postgres://demo" {
		t.Fatalf("unexpected env value: %s", value)
	}
}

func TestHelpers(t *testing.T) {
	if roundUSD(12.345) != 12.35 {
		t.Fatalf("unexpected roundUSD result")
	}
	if minInt(2, 3) != 2 || maxInt(2, 3) != 3 {
		t.Fatalf("unexpected min/max results")
	}
}

func TestSeededData(t *testing.T) {
	if len(seedProducts) == 0 || len(seedQuotes) == 0 || len(seedReservations) == 0 || len(seedOrders) == 0 {
		t.Fatal("expected seeded ecommerce data")
	}
}

func TestDecodePayload(t *testing.T) {
	payload, err := decodePayload[map[string]string]([]byte(`{"status":"ok"}`))
	if err != nil {
		t.Fatalf("expected decode ok, got %v", err)
	}
	if payload["status"] != "ok" {
		t.Fatalf("unexpected payload: %v", payload)
	}
}
