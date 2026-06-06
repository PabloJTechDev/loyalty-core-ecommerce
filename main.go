package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

const (
	maxBodyBytes                   = 1024 * 1024
	storefrontMinRedeemPoints      = 500
	storefrontRedemptionRate       = 100
	storefrontMaxRedeemablePercent = 30
	storefrontRedemptionRateLabel  = "100 pts = USD 1"
	storefrontAccrualRate          = 10 // pts per USD spent
)

var errPayloadTooLarge = errors.New("payload_too_large")

type logFields map[string]any

type app struct {
	db *pgxpool.Pool
}

type writer struct {
	http.ResponseWriter
	status int
}

type healthResponse struct {
	Status       string `json:"status"`
	Service      string `json:"service"`
	Storage      string `json:"storage"`
	Products     int32  `json:"products"`
	Orders       int32  `json:"orders"`
	Reservations int32  `json:"reservations"`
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

type reservationRulesApplied struct {
	MinRedeemPoints      int    `json:"minRedeemPoints"`
	RedemptionRate       string `json:"redemptionRate"`
	MaxRedeemablePercent int    `json:"maxRedeemablePercent"`
	AvailablePoints      int    `json:"availablePoints"`
	MaxAllowedPoints     int    `json:"maxAllowedPoints"`
}

type reservationState struct {
	Source         string                  `json:"source,omitempty"`
	ReservationID  string                  `json:"reservationId"`
	Status         string                  `json:"status"`
	ExpiresAt      *string                 `json:"expiresAt,omitempty"`
	Currency       string                  `json:"currency"`
	RequestedPts   int                     `json:"requestedPoints"`
	ReservedPoints int                     `json:"reservedPoints"`
	CoveredUSD     float64                 `json:"coveredUsd"`
	PayableUSD     float64                 `json:"payableUsd"`
	Message        string                  `json:"message,omitempty"`
	RulesApplied   reservationRulesApplied `json:"rulesApplied"`
}

type orderLine struct {
	ProductID       string  `json:"productId"`
	SKU             string  `json:"sku"`
	Name            string  `json:"name"`
	Quantity        int     `json:"quantity"`
	UnitPriceUSD    float64 `json:"unitPriceUsd"`
	LineSubtotalUSD float64 `json:"lineSubtotalUsd"`
	CategoryID      string  `json:"categoryId"`
	CategoryName    string  `json:"categoryName"`
}

type orderSummary struct {
	ItemCount       int     `json:"itemCount"`
	SubtotalUSD     float64 `json:"subtotalUsd"`
	RequestedPoints int     `json:"requestedPoints"`
	ReservedPoints  int     `json:"reservedPoints"`
	CoveredUSD      float64 `json:"coveredUsd"`
	PayableUSD      float64 `json:"payableUsd"`
}

type orderRecord struct {
	Source        string       `json:"source,omitempty"`
	OrderID       string       `json:"orderId"`
	ReservationID string       `json:"reservationId"`
	Status        string       `json:"status"`
	Currency      string       `json:"currency"`
	CreatedAt     string       `json:"createdAt"`
	Lines         []orderLine  `json:"lines"`
	Summary       orderSummary `json:"summary"`
	Message       string       `json:"message,omitempty"`
}

type reserveRequest struct {
	Items           []quoteLine `json:"items"`
	Lines           []quoteLine `json:"lines"`
	RequestedPoints *int        `json:"requestedPoints,omitempty"`
	AppliedPoints   *int        `json:"appliedPoints,omitempty"`
	AvailablePoints *int        `json:"availablePoints,omitempty"`
}

type placeOrderRequest struct {
	CustomerID      string      `json:"customerId"`
	ReservationID   string      `json:"reservationId"`
	Items           []quoteLine `json:"items"`
	Lines           []quoteLine `json:"lines"`
	RequestedPoints *int        `json:"requestedPoints,omitempty"`
	ReservedPoints  *int        `json:"reservedPoints,omitempty"`
	CoveredUSD      *float64    `json:"coveredUsd,omitempty"`
	PayableUSD      *float64    `json:"payableUsd,omitempty"`
}

type quoteSeed struct {
	QuoteID   string
	Payload   cartQuote
	CreatedAt time.Time
}

type reservationSeed struct {
	ReservationID string
	Payload       reservationState
	CreatedAt     time.Time
}

type orderSeed struct {
	OrderID   string
	Payload   orderRecord
	CreatedAt time.Time
}

var (
	metricsRegistry       = prometheus.NewRegistry()
	coreHTTPRequestsTotal = prometheus.NewCounterVec(
		prometheus.CounterOpts{Name: "loyalty_core_ecommerce_http_requests_total", Help: "Total HTTP requests handled by the ecommerce core service"},
		[]string{"method", "route", "status_class", "status_code"},
	)
	coreHTTPRequestDurationSeconds = prometheus.NewHistogramVec(
		prometheus.HistogramOpts{Name: "loyalty_core_ecommerce_http_request_duration_seconds", Help: "HTTP request latency in seconds for the ecommerce core service", Buckets: []float64{0.01, 0.025, 0.05, 0.1, 0.2, 0.35, 0.5, 0.75, 1, 1.5, 2, 3, 5}},
		[]string{"method", "route", "status_class", "status_code"},
	)
)

var seedProducts = []catalogProduct{
	{ProductID: "prod_headphones", Name: "Headphones Pro", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 129, PointsFrom: 8900, EligibilityTag: "mixed-checkout"},
	{ProductID: "prod_backpack", Name: "Travel Backpack", CategoryID: "lifestyle", CategoryName: "Lifestyle", PriceUSD: 59, PointsFrom: 4100, EligibilityTag: "starter-redemption"},
	{ProductID: "prod_watch", Name: "Smart Watch", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 189, PointsFrom: 12200, EligibilityTag: "premium-redemption"},
}

var seedQuotes = []quoteSeed{{
	QuoteID:   "quote_seed_001",
	Payload:   cartQuote{Currency: "USD", ItemCount: 3, SubtotalUSD: 247, MaxRedeemablePoints: 7410, PayableUSDAfterMaxRedemion: 172.9, Items: []quoteLine{{ProductID: "prod_headphones", Quantity: 1, UnitPriceUSD: 129, LineSubtotalUSD: 129}, {ProductID: "prod_backpack", Quantity: 2, UnitPriceUSD: 59, LineSubtotalUSD: 118}}},
	CreatedAt: time.Date(2026, 6, 5, 10, 0, 0, 0, time.UTC),
}}

var seedReservations = []reservationSeed{{
	ReservationID: "rsv_mock_002",
	Payload:       reservationState{Source: "core", ReservationID: "rsv_mock_002", Status: "confirmed", Currency: "USD", RequestedPts: 2000, ReservedPoints: 2000, CoveredUSD: 20, PayableUSD: 109, RulesApplied: reservationRulesApplied{MinRedeemPoints: storefrontMinRedeemPoints, RedemptionRate: storefrontRedemptionRateLabel, MaxRedeemablePercent: storefrontMaxRedeemablePercent, AvailablePoints: 15200, MaxAllowedPoints: 3870}},
	CreatedAt:     time.Date(2026, 6, 5, 10, 15, 0, 0, time.UTC),
}}

var seedOrders = []orderSeed{
	{OrderID: "ord_mock_002", Payload: orderRecord{Source: "core", OrderID: "ord_mock_002", ReservationID: "rsv_mock_002", Status: "placed", Currency: "USD", CreatedAt: time.Date(2026, 6, 5, 10, 30, 0, 0, time.UTC).Format(time.RFC3339), Lines: []orderLine{{ProductID: "prod_headphones", SKU: "SKU-HEADPHONES-001", Name: "Headphones Pro", Quantity: 1, UnitPriceUSD: 129, LineSubtotalUSD: 129, CategoryID: "electronics", CategoryName: "Electronics"}}, Summary: orderSummary{ItemCount: 1, SubtotalUSD: 129, RequestedPoints: 2000, ReservedPoints: 2000, CoveredUSD: 20, PayableUSD: 109}}, CreatedAt: time.Date(2026, 6, 5, 10, 30, 0, 0, time.UTC)},
	{OrderID: "ord_mock_001", Payload: orderRecord{Source: "core", OrderID: "ord_mock_001", ReservationID: "rsv_seed_001", Status: "placed", Currency: "USD", CreatedAt: time.Date(2026, 6, 4, 18, 0, 0, 0, time.UTC).Format(time.RFC3339), Lines: []orderLine{{ProductID: "prod_backpack", SKU: "SKU-BACKPACK-001", Name: "Travel Backpack", Quantity: 1, UnitPriceUSD: 59, LineSubtotalUSD: 59, CategoryID: "lifestyle", CategoryName: "Lifestyle"}}, Summary: orderSummary{ItemCount: 1, SubtotalUSD: 59, RequestedPoints: 1500, ReservedPoints: 1500, CoveredUSD: 15, PayableUSD: 44}}, CreatedAt: time.Date(2026, 6, 4, 18, 0, 0, 0, time.UTC)},
}

func init() {
	metricsRegistry.MustRegister(collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}), collectors.NewGoCollector(), coreHTTPRequestsTotal, coreHTTPRequestDurationSeconds)
}

func logEvent(event string, fields logFields) {
	payload := map[string]any{"ts": time.Now().UTC().Format(time.RFC3339), "service": "loyalty-core-ecommerce", "event": event}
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

func (w *writer) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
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

	server := &http.Server{Addr: fmt.Sprintf(":%d", port), Handler: app.routes(), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		logEvent("service.started", logFields{"port": port, "storage": "postgres"})
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("server error: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = server.Shutdown(shutdownCtx)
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

func statusClass(statusCode int) string { return fmt.Sprintf("%dxx", statusCode/100) }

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

func decodeJSONBody(r *http.Request, target any) error {
	limitedBody := io.LimitReader(r.Body, maxBodyBytes+1)
	body, err := io.ReadAll(limitedBody)
	if err != nil {
		return err
	}
	defer r.Body.Close()
	if len(body) > maxBodyBytes {
		return errPayloadTooLarge
	}
	if len(strings.TrimSpace(string(body))) == 0 {
		return io.EOF
	}
	if err := json.Unmarshal(body, target); err != nil {
		return err
	}
	return nil
}

func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(metricsRegistry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/health", a.handleHealth)
	mux.HandleFunc("/v1/catalog/products", a.handleListProducts)
	mux.HandleFunc("/v1/cart/quotes", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			a.handleListQuotes(w, r)
		case http.MethodPost:
			a.handleCreateQuote(w, r)
		default:
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
		}
	})
	mux.HandleFunc("/v1/reservations", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			a.handleListReservations(w, r)
		case http.MethodPost:
			a.handleCreateReservation(w, r)
		default:
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
		}
	})
	mux.HandleFunc("/v1/reservations/", a.handleReservationAction)
	mux.HandleFunc("/v1/orders", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			a.handleListOrders(w, r)
		case http.MethodPost:
			a.handleCreateOrder(w, r)
		default:
			writeJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
		}
	})
	mux.HandleFunc("/v1/orders/", a.handleGetOrderByID)

	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		startedAt := time.Now()
		wrapped := &writer{ResponseWriter: response, status: http.StatusOK}
		mux.ServeHTTP(wrapped, request)
		labels := prometheus.Labels{"method": request.Method, "route": normalizeRoute(request.URL.Path), "status_class": statusClass(wrapped.status), "status_code": strconv.Itoa(wrapped.status)}
		coreHTTPRequestsTotal.With(labels).Inc()
		coreHTTPRequestDurationSeconds.With(labels).Observe(time.Since(startedAt).Seconds())
	})
}

func (a *app) initDB(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS ecommerce_catalog_products (product_id TEXT PRIMARY KEY, name TEXT NOT NULL, category_id TEXT NOT NULL, category_name TEXT NOT NULL, price_usd NUMERIC(10,2) NOT NULL, points_from INTEGER NOT NULL, eligibility_tag TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE IF NOT EXISTS ecommerce_cart_quotes (quote_id TEXT PRIMARY KEY, payload JSONB NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE IF NOT EXISTS ecommerce_reservation_snapshots (reservation_id TEXT PRIMARY KEY, payload JSONB NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
		`CREATE TABLE IF NOT EXISTS ecommerce_order_snapshots (order_id TEXT PRIMARY KEY, payload JSONB NOT NULL, created_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`,
	}
	for _, statement := range statements {
		if _, err := a.db.Exec(ctx, statement); err != nil {
			return err
		}
	}
	for _, product := range seedProducts {
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_catalog_products (product_id, name, category_id, category_name, price_usd, points_from, eligibility_tag, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)
		ON CONFLICT (product_id) DO UPDATE SET name = EXCLUDED.name, category_id = EXCLUDED.category_id, category_name = EXCLUDED.category_name, price_usd = EXCLUDED.price_usd, points_from = EXCLUDED.points_from, eligibility_tag = EXCLUDED.eligibility_tag`, product.ProductID, product.Name, product.CategoryID, product.CategoryName, product.PriceUSD, product.PointsFrom, product.EligibilityTag, time.Now().UTC()); err != nil {
			return err
		}
	}
	for _, quote := range seedQuotes {
		payload, _ := json.Marshal(quote.Payload)
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_cart_quotes (quote_id, payload, created_at) VALUES ($1,$2::jsonb,$3) ON CONFLICT (quote_id) DO UPDATE SET payload = EXCLUDED.payload`, quote.QuoteID, string(payload), quote.CreatedAt); err != nil {
			return err
		}
	}
	for _, reservation := range seedReservations {
		payload, _ := json.Marshal(reservation.Payload)
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_reservation_snapshots (reservation_id, payload, created_at) VALUES ($1,$2::jsonb,$3) ON CONFLICT (reservation_id) DO UPDATE SET payload = EXCLUDED.payload`, reservation.ReservationID, string(payload), reservation.CreatedAt); err != nil {
			return err
		}
	}
	for _, order := range seedOrders {
		payload, _ := json.Marshal(order.Payload)
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_order_snapshots (order_id, payload, created_at) VALUES ($1,$2::jsonb,$3) ON CONFLICT (order_id) DO UPDATE SET payload = EXCLUDED.payload`, order.OrderID, string(payload), order.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

func (a *app) handleHealth(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 3*time.Second)
	defer cancel()
	result := healthResponse{Status: "ok", Service: "loyalty-core-ecommerce", Storage: "postgres"}
	queries := []struct {
		query  string
		target *int32
	}{
		{`SELECT COUNT(*)::int FROM ecommerce_catalog_products`, &result.Products},
		{`SELECT COUNT(*)::int FROM ecommerce_order_snapshots`, &result.Orders},
		{`SELECT COUNT(*)::int FROM ecommerce_reservation_snapshots`, &result.Reservations},
	}
	for _, item := range queries {
		if err := a.db.QueryRow(ctx, item.query).Scan(item.target); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]any{"status": "error", "service": "loyalty-core-ecommerce", "message": "database_unavailable"})
			return
		}
	}
	writeJSON(response, http.StatusOK, result)
}

func (a *app) handleListProducts(response http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	rows, err := a.db.Query(ctx, `SELECT product_id, name, category_id, category_name, price_usd, points_from, eligibility_tag FROM ecommerce_catalog_products ORDER BY category_name ASC, name ASC`)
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

func (a *app) handleCreateQuote(response http.ResponseWriter, request *http.Request) {
	var payload reserveRequest
	if err := decodeJSONBody(request, &payload); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": "invalid_payload"})
		return
	}
	items := payload.Items
	if len(items) == 0 {
		items = payload.Lines
	}
	quote, err := a.buildQuote(request.Context(), items)
	if err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": err.Error()})
		return
	}
	quoteID := fmt.Sprintf("quote_%d", time.Now().UnixNano())
	body, _ := json.Marshal(quote)
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_cart_quotes (quote_id, payload, created_at) VALUES ($1,$2::jsonb,$3)`, quoteID, string(body), time.Now().UTC()); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	writeJSON(response, http.StatusCreated, map[string]any{"total": 1, "items": []cartQuote{quote}})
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

func (a *app) handleCreateReservation(response http.ResponseWriter, request *http.Request) {
	var payload reserveRequest
	if err := decodeJSONBody(request, &payload); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": "invalid_payload"})
		return
	}
	items := payload.Items
	if len(items) == 0 {
		items = payload.Lines
	}
	quote, err := a.buildQuote(request.Context(), items)
	if err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": err.Error()})
		return
	}
	availablePoints := quote.MaxRedeemablePoints
	if payload.AvailablePoints != nil {
		availablePoints = maxInt(0, *payload.AvailablePoints)
	}
	maxAllowedPoints := minInt(quote.MaxRedeemablePoints, availablePoints)
	requestedPoints := maxAllowedPoints
	if payload.RequestedPoints != nil {
		requestedPoints = maxInt(0, *payload.RequestedPoints)
	}
	if payload.AppliedPoints != nil {
		requestedPoints = maxInt(0, *payload.AppliedPoints)
	}
	reservedPoints := 0
	status := "rejected"
	if quote.MaxRedeemablePoints >= storefrontMinRedeemPoints && requestedPoints >= storefrontMinRedeemPoints && maxAllowedPoints >= storefrontMinRedeemPoints {
		reservedPoints = minInt(requestedPoints, maxAllowedPoints)
		status = "reserved"
	}
	coveredUsd := roundUSD(float64(reservedPoints) / storefrontRedemptionRate)
	payableUsd := roundUSD(math.Max(0, quote.SubtotalUSD-coveredUsd))
	reservationID := fmt.Sprintf("rsv_%d", time.Now().UnixNano())
	expiresAt := time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339)
	reservation := reservationState{Source: "core", ReservationID: reservationID, Status: status, Currency: "USD", RequestedPts: requestedPoints, ReservedPoints: reservedPoints, CoveredUSD: coveredUsd, PayableUSD: payableUsd, RulesApplied: reservationRulesApplied{MinRedeemPoints: storefrontMinRedeemPoints, RedemptionRate: storefrontRedemptionRateLabel, MaxRedeemablePercent: storefrontMaxRedeemablePercent, AvailablePoints: availablePoints, MaxAllowedPoints: maxAllowedPoints}}
	if status == "reserved" {
		reservation.ExpiresAt = &expiresAt
	}
	if status == "reserved" {
		reservation.Message = "Points reserved successfully using the core ecommerce reservation flow."
	} else {
		reservation.Message = fmt.Sprintf("At least %d points must be applied and available before reserving.", storefrontMinRedeemPoints)
	}
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	body, _ := json.Marshal(reservation)
	if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_reservation_snapshots (reservation_id, payload, created_at) VALUES ($1,$2::jsonb,$3) ON CONFLICT (reservation_id) DO UPDATE SET payload = EXCLUDED.payload`, reservationID, string(body), time.Now().UTC()); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	writeJSON(response, http.StatusCreated, reservation)
}

func (a *app) handleReservationAction(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "path": request.URL.Path})
		return
	}
	path := strings.TrimPrefix(request.URL.Path, "/v1/reservations/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 {
		writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "path": request.URL.Path})
		return
	}
	reservationID, action := parts[0], parts[1]
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	var payloadBytes []byte
	if err := a.db.QueryRow(ctx, `SELECT payload FROM ecommerce_reservation_snapshots WHERE reservation_id = $1`, reservationID).Scan(&payloadBytes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "reservationId": reservationID})
			return
		}
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	reservation, err := decodePayload[reservationState](payloadBytes)
	if err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "payload_decode_failed"})
		return
	}
	switch action {
	case "confirm":
		if reservation.Status == "confirmed" {
			writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": fmt.Sprintf("Reservation %s is already confirmed.", reservationID)})
			return
		}
		if reservation.Status == "cancelled" {
			writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": fmt.Sprintf("Reservation %s is already cancelled and cannot be confirmed.", reservationID)})
			return
		}
		reservation.Status = "confirmed"
		reservation.ExpiresAt = nil
		reservation.Message = "Reservation confirmed successfully using the core ecommerce reservation flow."
	case "cancel":
		if reservation.Status == "cancelled" {
			writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": fmt.Sprintf("Reservation %s is already cancelled.", reservationID)})
			return
		}
		if reservation.Status == "confirmed" {
			writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": fmt.Sprintf("Reservation %s is already confirmed and cannot be cancelled.", reservationID)})
			return
		}
		reservation.Status = "cancelled"
		reservation.ExpiresAt = nil
		reservation.Message = "Reservation cancelled successfully using the core ecommerce reservation flow."
	default:
		writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "path": request.URL.Path})
		return
	}
	body, _ := json.Marshal(reservation)
	if _, err := a.db.Exec(ctx, `UPDATE ecommerce_reservation_snapshots SET payload = $2::jsonb WHERE reservation_id = $1`, reservationID, string(body)); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	writeJSON(response, http.StatusCreated, reservation)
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
	items := make([]orderRecord, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
			return
		}
		order, err := decodePayload[orderRecord](payload)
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

func (a *app) handleGetOrderByID(response http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "path": request.URL.Path})
		return
	}

	orderID := strings.TrimSpace(strings.TrimPrefix(request.URL.Path, "/v1/orders/"))
	if orderID == "" || strings.Contains(orderID, "/") {
		writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "path": request.URL.Path})
		return
	}

	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()

	var payload []byte
	if err := a.db.QueryRow(ctx, `SELECT payload FROM ecommerce_order_snapshots WHERE order_id = $1`, orderID).Scan(&payload); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "orderId": orderID})
			return
		}
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}

	order, err := decodePayload[orderRecord](payload)
	if err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "payload_decode_failed"})
		return
	}

	writeJSON(response, http.StatusOK, order)
}

func (a *app) handleCreateOrder(response http.ResponseWriter, request *http.Request) {
	var payload placeOrderRequest
	if err := decodeJSONBody(request, &payload); err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": "invalid_payload"})
		return
	}
	if strings.TrimSpace(payload.ReservationID) == "" {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": "reservationId is required before placing an order."})
		return
	}
	ctx, cancel := context.WithTimeout(request.Context(), 5*time.Second)
	defer cancel()
	var reservationBytes []byte
	if err := a.db.QueryRow(ctx, `SELECT payload FROM ecommerce_reservation_snapshots WHERE reservation_id = $1`, payload.ReservationID).Scan(&reservationBytes); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(response, http.StatusNotFound, map[string]string{"status": "not_found", "reservationId": payload.ReservationID})
			return
		}
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	reservation, err := decodePayload[reservationState](reservationBytes)
	if err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "payload_decode_failed"})
		return
	}
	if reservation.Status != "confirmed" {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": fmt.Sprintf("Reservation %s must be confirmed before placing an order.", payload.ReservationID)})
		return
	}
	var existing int
	if err := a.db.QueryRow(ctx, `SELECT COUNT(*)::int FROM ecommerce_order_snapshots WHERE (payload->>'reservationId') = $1`, payload.ReservationID).Scan(&existing); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	if existing > 0 {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": fmt.Sprintf("Order already placed for reservation %s.", payload.ReservationID)})
		return
	}
	items := payload.Items
	if len(items) == 0 {
		items = payload.Lines
	}
	if len(items) == 0 {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": "At least one order line is required before placing an order."})
		return
	}
	mappedLines, subtotalUsd, err := a.mapOrderLines(ctx, items)
	if err != nil {
		writeJSON(response, http.StatusBadRequest, map[string]string{"status": "error", "message": err.Error()})
		return
	}
	requestedPoints := reservation.RequestedPts
	if payload.RequestedPoints != nil {
		requestedPoints = maxInt(0, *payload.RequestedPoints)
	}
	reservedPoints := reservation.ReservedPoints
	if payload.ReservedPoints != nil {
		reservedPoints = maxInt(0, *payload.ReservedPoints)
	}
	coveredUsd := reservation.CoveredUSD
	if payload.CoveredUSD != nil {
		coveredUsd = roundUSD(*payload.CoveredUSD)
	}
	payableUsd := roundUSD(math.Max(0, subtotalUsd-coveredUsd))
	if payload.PayableUSD != nil {
		payableUsd = roundUSD(*payload.PayableUSD)
	}
	order := orderRecord{Source: "core", OrderID: fmt.Sprintf("ord_%d", time.Now().UnixNano()), ReservationID: payload.ReservationID, Status: "placed", Currency: "USD", CreatedAt: time.Now().UTC().Format(time.RFC3339), Lines: mappedLines, Summary: orderSummary{ItemCount: totalQuantity(mappedLines), SubtotalUSD: subtotalUsd, RequestedPoints: requestedPoints, ReservedPoints: reservedPoints, CoveredUSD: coveredUsd, PayableUSD: payableUsd}, Message: "Order placed successfully using the core ecommerce order flow."}
	body, _ := json.Marshal(order)
	if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_order_snapshots (order_id, payload, created_at) VALUES ($1,$2::jsonb,$3)`, order.OrderID, string(body), time.Now().UTC()); err != nil {
		writeJSON(response, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	writeJSON(response, http.StatusCreated, order)

	// Notify core-points asynchronously
	go notifyPointsRedemption(payload.CustomerID, order.OrderID, order.Summary.ReservedPoints)
	go notifyPointsAccrual(payload.CustomerID, order.OrderID, order.Summary.SubtotalUSD)
}

func (a *app) buildQuote(ctx context.Context, items []quoteLine) (cartQuote, error) {
	mappedLines, subtotalUsd, err := a.mapOrderLines(ctx, items)
	if err != nil {
		return cartQuote{}, err
	}
	itemCount := totalQuantity(mappedLines)
	maxRedeemableUsd := roundUSD(subtotalUsd * (float64(storefrontMaxRedeemablePercent) / 100))
	maxRedeemablePoints := int(math.Round(maxRedeemableUsd * storefrontRedemptionRate))
	return cartQuote{Currency: "USD", ItemCount: itemCount, SubtotalUSD: subtotalUsd, MaxRedeemablePoints: maxRedeemablePoints, PayableUSDAfterMaxRedemion: roundUSD(subtotalUsd - maxRedeemableUsd), Items: toQuoteLines(mappedLines)}, nil
}

func (a *app) mapOrderLines(ctx context.Context, items []quoteLine) ([]orderLine, float64, error) {
	if len(items) == 0 {
		return nil, 0, errors.New("Cart is empty. Add at least one item before reserving points.")
	}
	mapped := make([]orderLine, 0, len(items))
	subtotal := 0.0
	for _, item := range items {
		if item.Quantity <= 0 {
			continue
		}
		var product catalogProduct
		if err := a.db.QueryRow(ctx, `SELECT product_id, name, category_id, category_name, price_usd, points_from, eligibility_tag FROM ecommerce_catalog_products WHERE product_id = $1`, item.ProductID).Scan(&product.ProductID, &product.Name, &product.CategoryID, &product.CategoryName, &product.PriceUSD, &product.PointsFrom, &product.EligibilityTag); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return nil, 0, fmt.Errorf("Ecommerce product %s not found", item.ProductID)
			}
			return nil, 0, errors.New("database_unavailable")
		}
		lineSubtotal := roundUSD(product.PriceUSD * float64(item.Quantity))
		subtotal += lineSubtotal
		mapped = append(mapped, orderLine{ProductID: product.ProductID, SKU: fmt.Sprintf("SKU-%s", strings.ToUpper(strings.ReplaceAll(product.ProductID, "prod_", ""))), Name: product.Name, Quantity: item.Quantity, UnitPriceUSD: product.PriceUSD, LineSubtotalUSD: lineSubtotal, CategoryID: product.CategoryID, CategoryName: product.CategoryName})
	}
	if len(mapped) == 0 {
		return nil, 0, errors.New("Cart is empty. Add at least one item before reserving points.")
	}
	return mapped, roundUSD(subtotal), nil
}

func totalQuantity(lines []orderLine) int {
	total := 0
	for _, line := range lines {
		total += line.Quantity
	}
	return total
}

func toQuoteLines(lines []orderLine) []quoteLine {
	items := make([]quoteLine, 0, len(lines))
	for _, line := range lines {
		items = append(items, quoteLine{ProductID: line.ProductID, Quantity: line.Quantity, UnitPriceUSD: line.UnitPriceUSD, LineSubtotalUSD: line.LineSubtotalUSD})
	}
	return items
}

func roundUSD(value float64) float64 { return math.Round(value*100) / 100 }
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// ─── Points integration ──────────────────────────────────────────────────────

func corePointsURL() string {
	if url := os.Getenv("CORE_POINTS_BASE_URL"); url != "" {
		return strings.TrimRight(url, "/")
	}
	return "http://localhost:3001"
}

func notifyPointsAccrual(customerID, orderID string, subtotalUSD float64) {
	if customerID == "" {
		return
	}
	earned := int(math.Round(subtotalUSD * storefrontAccrualRate))
	if earned <= 0 {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"customerId":  customerID,
		"points":      earned,
		"referenceId": orderID,
		"source":      "core-ecommerce",
		"description": fmt.Sprintf("Purchase accrual for order %s (%.2f USD × %d pts/USD)", orderID, subtotalUSD, storefrontAccrualRate),
	})
	url := corePointsURL() + "/v1/points/accrue"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		log.Printf("points_accrue: build request failed: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("points_accrue: request failed: %v", err)
		return
	}
	defer resp.Body.Close()
	log.Printf("points_accrue: order=%s customer=%s earned=%d status=%d", orderID, customerID, earned, resp.StatusCode)
}

func notifyPointsRedemption(customerID, orderID string, redeemedPoints int) {
	if customerID == "" || redeemedPoints <= 0 {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"customerId":  customerID,
		"points":      redeemedPoints,
		"referenceId": orderID,
		"source":      "core-ecommerce",
		"description": fmt.Sprintf("Points redeemed for order %s (%d pts)", orderID, redeemedPoints),
	})
	url := corePointsURL() + "/v1/points/redeem"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		log.Printf("points_redeem: build request failed: %v", err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		log.Printf("points_redeem: request failed: %v", err)
		return
	}
	defer resp.Body.Close()
	log.Printf("points_redeem: order=%s customer=%s redeemed=%d status=%d", orderID, customerID, redeemedPoints, resp.StatusCode)
}
