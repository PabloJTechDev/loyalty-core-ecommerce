package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

type logFields map[string]any

func logEvent(event string, fields logFields) {
	payload := map[string]any{
		"ts":      time.Now().UTC().Format(time.RFC3339),
		"service": "loyalty-core-ecommerce",
		"event":   event,
	}

	for key, value := range fields {
		if value != nil {
			payload[key] = value
		}
	}

	bytes, err := json.Marshal(payload)
	if err != nil {
		fmt.Printf("{\"ts\":\"%s\",\"service\":\"loyalty-core-ecommerce\",\"event\":\"logger.error\",\"message\":\"json_marshal_failed\"}\n", time.Now().UTC().Format(time.RFC3339))
		return
	}

	fmt.Println(string(bytes))
}

var (
	metricsRegistry = prometheus.NewRegistry()
	coreHTTPRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{
			Name: "loyalty_core_ecommerce_http_requests_total",
			Help: "Total HTTP requests handled by the ecommerce core service",
		},
		[]string{"method", "route", "status_class", "status_code"},
	)
	coreHTTPRequestDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{
			Name:    "loyalty_core_ecommerce_http_request_duration_seconds",
			Help:    "HTTP request latency in seconds for the ecommerce core service",
			Buckets: []float64{0.01, 0.025, 0.05, 0.1, 0.2, 0.35, 0.5, 0.75, 1, 1.5, 2, 3, 5},
		},
		[]string{"method", "route", "status_class", "status_code"},
	)
)

func init() {
	metricsRegistry.MustRegister(
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		collectors.NewGoCollector(),
		coreHTTPRequestsTotal,
		coreHTTPRequestDurationSeconds,
	)
}

type writer struct {
	http.ResponseWriter
	status int
}

func (w *writer) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

type healthResponse struct {
	Status   string `json:"status"`
	Service  string `json:"service"`
	Storage  string `json:"storage"`
	Products int    `json:"products"`
	Orders   int    `json:"orders"`
}

type catalogProduct struct {
	ProductID      string  `json:"productId"`
	Name           string  `json:"name"`
	CategoryID     string  `json:"categoryId"`
	CategoryName   string  `json:"categoryName"`
	PriceUSD       float64 `json:"priceUsd"`
	PointsFrom     int     `json:"pointsFrom"`
	EligibilityTag string  `json:"eligibilityTag"`
}

type quoteLine struct {
	ProductID       string  `json:"productId"`
	Quantity        int     `json:"quantity"`
	UnitPriceUSD    float64 `json:"unitPriceUsd"`
	LineSubtotalUSD float64 `json:"lineSubtotalUsd"`
}

type cartQuote struct {
	Currency                   string      `json:"currency"`
	ItemCount                  int         `json:"itemCount"`
	SubtotalUSD                float64     `json:"subtotalUsd"`
	MaxRedeemablePoints        int         `json:"maxRedeemablePoints"`
	PayableUSDAfterMaxRedemion float64     `json:"payableUsdAfterMaxRedemption"`
	Items                      []quoteLine `json:"items"`
}

type reservationState struct {
	ReservationID string  `json:"reservationId"`
	Status        string  `json:"status"`
	RequestedPts  int     `json:"requestedPoints"`
	CoveredUSD    float64 `json:"coveredUsd"`
	PayableUSD    float64 `json:"payableUsd"`
}

type orderSnapshot struct {
	OrderID        string    `json:"orderId"`
	Status         string    `json:"status"`
	PayableUSD     float64   `json:"payableUsd"`
	ReservedPoints int       `json:"reservedPoints"`
	CreatedAt      time.Time `json:"createdAt"`
}

func getPort() int {
	portValue := strings.TrimSpace(os.Getenv("PORT"))
	if portValue == "" {
		return 3006
	}

	port, err := strconv.Atoi(portValue)
	if err != nil || port <= 0 {
		log.Printf("invalid PORT %q, falling back to 3006", portValue)
		return 3006
	}

	return port
}

func normalizeRoute(path string) string {
	switch {
	case strings.HasPrefix(path, "/v1/catalog/products/"):
		return "/v1/catalog/products/:productId"
	case strings.HasPrefix(path, "/v1/orders/"):
		return "/v1/orders/:orderId"
	case strings.HasPrefix(path, "/v1/reservations/"):
		return "/v1/reservations/:reservationId"
	default:
		return path
	}
}

func statusClass(statusCode int) string {
	return fmt.Sprintf("%dxx", statusCode/100)
}

func withMetrics(route string, handler http.HandlerFunc) http.HandlerFunc {
	return func(response http.ResponseWriter, request *http.Request) {
		startedAt := time.Now()
		wrapped := &writer{ResponseWriter: response, status: http.StatusOK}
		handler(wrapped, request)

		labels := prometheus.Labels{
			"method":       request.Method,
			"route":        normalizeRoute(route),
			"status_class": statusClass(wrapped.status),
			"status_code":  strconv.Itoa(wrapped.status),
		}
		coreHTTPRequestsTotal.With(labels).Inc()
		coreHTTPRequestDurationSeconds.With(labels).Observe(time.Since(startedAt).Seconds())
	}
}

func writeJSON(response http.ResponseWriter, status int, payload any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(payload)
}

var products = []catalogProduct{
	{ProductID: "prod_headphones", Name: "Headphones Pro", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 129, PointsFrom: 8900, EligibilityTag: "mixed-checkout"},
	{ProductID: "prod_backpack", Name: "Travel Backpack", CategoryID: "lifestyle", CategoryName: "Lifestyle", PriceUSD: 59, PointsFrom: 4100, EligibilityTag: "starter-redemption"},
	{ProductID: "prod_watch", Name: "Smart Watch", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 189, PointsFrom: 12200, EligibilityTag: "premium-redemption"},
}

var quotes = []cartQuote{
	{
		Currency:                   "USD",
		ItemCount:                  3,
		SubtotalUSD:                247,
		MaxRedeemablePoints:        7410,
		PayableUSDAfterMaxRedemion: 172.9,
		Items: []quoteLine{
			{ProductID: "prod_headphones", Quantity: 1, UnitPriceUSD: 129, LineSubtotalUSD: 129},
			{ProductID: "prod_backpack", Quantity: 2, UnitPriceUSD: 59, LineSubtotalUSD: 118},
		},
	},
}

var reservations = []reservationState{
	{ReservationID: "rsv_mock_002", Status: "confirmed", RequestedPts: 2000, CoveredUSD: 20, PayableUSD: 109},
}

var orders = []orderSnapshot{
	{OrderID: "ord_mock_002", Status: "placed", PayableUSD: 109, ReservedPoints: 2000, CreatedAt: time.Date(2026, 6, 5, 10, 30, 0, 0, time.UTC)},
	{OrderID: "ord_mock_001", Status: "placed", PayableUSD: 44, ReservedPoints: 1500, CreatedAt: time.Date(2026, 6, 4, 18, 0, 0, 0, time.UTC)},
}

func main() {
	port := getPort()
	mux := http.NewServeMux()

	mux.Handle("/metrics", promhttp.HandlerFor(metricsRegistry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/health", withMetrics("/health", func(response http.ResponseWriter, request *http.Request) {
		writeJSON(response, http.StatusOK, healthResponse{
			Status:   "ok",
			Service:  "loyalty-core-ecommerce",
			Storage:  "mock-memory",
			Products: len(products),
			Orders:   len(orders),
		})
	}))

	mux.HandleFunc("/v1/catalog/products", withMetrics("/v1/catalog/products", func(response http.ResponseWriter, request *http.Request) {
		writeJSON(response, http.StatusOK, map[string]any{"total": len(products), "items": products})
	}))

	mux.HandleFunc("/v1/cart/quotes", withMetrics("/v1/cart/quotes", func(response http.ResponseWriter, request *http.Request) {
		writeJSON(response, http.StatusOK, map[string]any{"total": len(quotes), "items": quotes})
	}))

	mux.HandleFunc("/v1/reservations", withMetrics("/v1/reservations", func(response http.ResponseWriter, request *http.Request) {
		writeJSON(response, http.StatusOK, map[string]any{"total": len(reservations), "items": reservations})
	}))

	mux.HandleFunc("/v1/orders", withMetrics("/v1/orders", func(response http.ResponseWriter, request *http.Request) {
		writeJSON(response, http.StatusOK, map[string]any{"total": len(orders), "items": orders})
	}))

	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	logEvent("service.started", logFields{
		"port":    port,
		"storage": "mock-memory",
	})

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}
