package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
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

type app struct {
	db *pgxpool.Pool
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
	Products int32  `json:"products"`
	Orders   int32  `json:"orders"`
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

type quoteSeed struct {
	QuoteID    string
	Payload    cartQuote
	CreatedAt  time.Time
}

type reservationSeed struct {
	ReservationID string
	Payload       reservationState
	CreatedAt     time.Time
}

type orderSeed struct {
	OrderID   string
	Payload   orderSnapshot
	CreatedAt time.Time
}

var seedProducts = []catalogProduct{
	{ProductID: "prod_headphones", Name: "Headphones Pro", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 129, PointsFrom: 8900, EligibilityTag: "mixed-checkout"},
	{ProductID: "prod_backpack", Name: "Travel Backpack", CategoryID: "lifestyle", CategoryName: "Lifestyle", PriceUSD: 59, PointsFrom: 4100, EligibilityTag: "starter-redemption"},
	{ProductID: "prod_watch", Name: "Smart Watch", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 189, PointsFrom: 12200, EligibilityTag: "premium-redemption"},
}

var seedQuotes = []quoteSeed{
	{
		QuoteID: "quote_seed_001",
		Payload: cartQuote{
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
		CreatedAt: time.Date(2026, 6, 5, 10, 0, 0, 0, time.UTC),
	},
}

var seedReservations = []reservationSeed{
	{
		ReservationID: "rsv_mock_002",
		Payload: reservationState{ReservationID: "rsv_mock_002", Status: "confirmed", RequestedPts: 2000, CoveredUSD: 20, PayableUSD: 109},
		CreatedAt:     time.Date(2026, 6, 5, 10, 15, 0, 0, time.UTC),
	},
}

var seedOrders = []orderSeed{
	{
		OrderID:   "ord_mock_002",
		Payload:   orderSnapshot{OrderID: "ord_mock_002", Status: "placed", PayableUSD: 109, ReservedPoints: 2000, CreatedAt: time.Date(2026, 6, 5, 10, 30, 0, 0, time.UTC)},
		CreatedAt: time.Date(2026, 6, 5, 10, 30, 0, 0, time.UTC),
	},
	{
		OrderID:   "ord_mock_001",
		Payload:   orderSnapshot{OrderID: "ord_mock_001", Status: "placed", PayableUSD: 44, ReservedPoints: 1500, CreatedAt: time.Date(2026, 6, 4, 18, 0, 0, 0, time.UTC)},
		CreatedAt: time.Date(2026, 6, 4, 18, 0, 0, 0, time.UTC),
	},
}

func main() {
	ctx := context.Background()
	databaseURL, err := mustEnv("DATABASE_URL")
	if err != nil {
		log.Fatalf("Failed to start core-ecommerce: %v", err)
	}

	port := getPort()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}
	defer pool.Close()

	app := &app{db: pool}
	if err := app.initDB(ctx); err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           app.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		logEvent("service.started", logFields{
			"port":    port,
			"storage": "postgres",
		})
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown error: %v", err)
	}
}

func mustEnv(key string) (string, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return "", fmt.Errorf("%s is required", key)
	}
	return value, nil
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

func writeJSON(response http.ResponseWriter, status int, payload any) {
	response.Header().Set("Content-Type", "application/json")
	response.WriteHeader(status)
	_ = json.NewEncoder(response).Encode(payload)
}

func decodePayload[T any](bytes []byte) (T, error) {
	var payload T
	err := json.Unmarshal(bytes, &payload)
	return payload, err
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(metricsRegistry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/health", a.handleHealth)
	mux.HandleFunc("/v1/catalog/products", a.handleListProducts)
	mux.HandleFunc("/v1/cart/quotes", a.handleListQuotes)
	mux.HandleFunc("/v1/reservations", a.handleListReservations)
	mux.HandleFunc("/v1/orders", a.handleListOrders)

	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		startedAt := time.Now()
		wrapped := &writer{ResponseWriter: response, status: http.StatusOK}
		mux.ServeHTTP(wrapped, request)

		labels := prometheus.Labels{
			"method":       request.Method,
			"route":        normalizeRoute(request.URL.Path),
			"status_class": statusClass(wrapped.status),
			"status_code":  strconv.Itoa(wrapped.status),
		}
		coreHTTPRequestsTotal.With(labels).Inc()
		coreHTTPRequestDurationSeconds.With(labels).Observe(time.Since(startedAt).Seconds())
	})
}

func (a *app) initDB(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS ecommerce_catalog_products (
			product_id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			category_id TEXT NOT NULL,
			category_name TEXT NOT NULL,
			price_usd NUMERIC(10,2) NOT NULL,
			points_from INTEGER NOT NULL,
			eligibility_tag TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS ecommerce_cart_quotes (
			quote_id TEXT PRIMARY KEY,
			payload JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS ecommerce_reservation_snapshots (
			reservation_id TEXT PRIMARY KEY,
			payload JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
		`CREATE TABLE IF NOT EXISTS ecommerce_order_snapshots (
			order_id TEXT PRIMARY KEY,
			payload JSONB NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
		)`,
	}

	for _, statement := range statements {
		if _, err := a.db.Exec(ctx, statement); err != nil {
			return err
		}
	}

	for _, product := range seedProducts {
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_catalog_products (
			product_id, name, category_id, category_name, price_usd, points_from, eligibility_tag, created_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (product_id) DO UPDATE SET
			name = EXCLUDED.name,
			category_id = EXCLUDED.category_id,
			category_name = EXCLUDED.category_name,
			price_usd = EXCLUDED.price_usd,
			points_from = EXCLUDED.points_from,
			eligibility_tag = EXCLUDED.eligibility_tag`,
			product.ProductID,
			product.Name,
			product.CategoryID,
			product.CategoryName,
			product.PriceUSD,
			product.PointsFrom,
			product.EligibilityTag,
			time.Now().UTC(),
		); err != nil {
			return err
		}
	}

	for _, quote := range seedQuotes {
		payload, err := json.Marshal(quote.Payload)
		if err != nil {
			return err
		}
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_cart_quotes (quote_id, payload, created_at)
		VALUES ($1,$2::jsonb,$3)
		ON CONFLICT (quote_id) DO UPDATE SET payload = EXCLUDED.payload`, quote.QuoteID, string(payload), quote.CreatedAt); err != nil {
			return err
		}
	}

	for _, reservation := range seedReservations {
		payload, err := json.Marshal(reservation.Payload)
		if err != nil {
			return err
		}
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_reservation_snapshots (reservation_id, payload, created_at)
		VALUES ($1,$2::jsonb,$3)
		ON CONFLICT (reservation_id) DO UPDATE SET payload = EXCLUDED.payload`, reservation.ReservationID, string(payload), reservation.CreatedAt); err != nil {
			return err
		}
	}

	for _, order := range seedOrders {
		payload, err := json.Marshal(order.Payload)
		if err != nil {
			return err
		}
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_order_snapshots (order_id, payload, created_at)
		VALUES ($1,$2::jsonb,$3)
		ON CONFLICT (order_id) DO UPDATE SET payload = EXCLUDED.payload`, order.OrderID, string(payload), order.CreatedAt); err != nil {
			return err
		}
	}

	return nil
}

func (a *app) handleHealth(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
	defer cancel()

	result := healthResponse{
		Status:  "ok",
		Service: "loyalty-core-ecommerce",
		Storage: "postgres",
	}

	queries := []struct {
		query  string
		target *int32
	}{
		{query: `SELECT COUNT(*)::int FROM ecommerce_catalog_products`, target: &result.Products},
		{query: `SELECT COUNT(*)::int FROM ecommerce_order_snapshots`, target: &result.Orders},
	}

	for _, item := range queries {
		if err := a.db.QueryRow(ctx, item.query).Scan(item.target); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]any{
				"status":  "error",
				"service": "loyalty-core-ecommerce",
				"message": "database_unavailable",
			})
			return
		}
	}

	writeJSON(response, http.StatusOK, result)
}

func (a *app) handleListProducts(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()

	rows, err := a.db.Query(ctx, `SELECT product_id, name, category_id, category_name, price_usd, points_from, eligibility_tag
		FROM ecommerce_catalog_products
		ORDER BY category_name ASC, name ASC`)
	if err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	defer rows.Close()

	items := make([]catalogProduct, 0)
	for rows.Next() {
		var item catalogProduct
		if err := rows.Scan(&item.ProductID, &item.Name, &item.CategoryID, &item.CategoryName, &item.PriceUSD, &item.PointsFrom, &item.EligibilityTag); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
			return
		}
		items = append(items, item)
	}

	if err := rows.Err(); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}

	writeJSON(response, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

func (a *app) handleListQuotes(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()

	rows, err := a.db.Query(ctx, `SELECT payload FROM ecommerce_cart_quotes ORDER BY created_at DESC`)
	if err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	defer rows.Close()

	items := make([]cartQuote, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
			return
		}
		quote, err := decodePayload[cartQuote](payload)
		if err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "payload_decode_failed"})
			return
		}
		items = append(items, quote)
	}

	if err := rows.Err(); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}

	writeJSON(response, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

func (a *app) handleListReservations(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()

	rows, err := a.db.Query(ctx, `SELECT payload FROM ecommerce_reservation_snapshots ORDER BY created_at DESC`)
	if err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	defer rows.Close()

	items := make([]reservationState, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
			return
		}
		reservation, err := decodePayload[reservationState](payload)
		if err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "payload_decode_failed"})
			return
		}
		items = append(items, reservation)
	}

	if err := rows.Err(); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}

	writeJSON(response, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

func (a *app) handleListOrders(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()

	rows, err := a.db.Query(ctx, `SELECT payload FROM ecommerce_order_snapshots ORDER BY created_at DESC`)
	if err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	defer rows.Close()

	items := make([]orderSnapshot, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
			return
		}
		order, err := decodePayload[orderSnapshot](payload)
		if err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "payload_decode_failed"})
			return
		}
		items = append(items, order)
	}

	if err := rows.Err(); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}

	writeJSON(response, http.StatusOK, map[string]any{"total": len(items), "items": items})
}
