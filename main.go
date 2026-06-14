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

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/cart"
	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/catalog"
	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/checkout"
	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/orders"
	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/pointsclient"
	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// ─── Seed data ───────────────────────────────────────────────────────────────

type quoteSeed struct {
	QuoteID   string
	Payload   cart.Quote
	CreatedAt time.Time
}

type reservationSeed struct {
	ReservationID string
	Payload       checkout.ReservationState
	CreatedAt     time.Time
}

type orderSeed struct {
	OrderID   string
	Payload   orders.OrderRecord
	CreatedAt time.Time
}

var seedProducts = []catalog.Product{
	{ProductID: "prod_headphones", Name: "Headphones Pro", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 129, PointsFrom: 8900, EligibilityTag: "mixed-checkout"},
	{ProductID: "prod_backpack", Name: "Travel Backpack", CategoryID: "lifestyle", CategoryName: "Lifestyle", PriceUSD: 59, PointsFrom: 4100, EligibilityTag: "starter-redemption"},
	{ProductID: "prod_watch", Name: "Smart Watch", CategoryID: "electronics", CategoryName: "Electronics", PriceUSD: 189, PointsFrom: 12200, EligibilityTag: "premium-redemption"},
}

var seedQuotes = []quoteSeed{{
	QuoteID: "quote_seed_001",
	Payload: cart.Quote{
		Currency:                   "USD",
		ItemCount:                  3,
		SubtotalUSD:                247,
		MaxRedeemablePoints:        7410,
		PayableUSDAfterMaxRedemion: 172.9,
		Items: []cart.QuoteLine{
			{ProductID: "prod_headphones", Quantity: 1, UnitPriceUSD: 129, LineSubtotalUSD: 129},
			{ProductID: "prod_backpack", Quantity: 2, UnitPriceUSD: 59, LineSubtotalUSD: 118},
		},
	},
	CreatedAt: time.Date(2026, 6, 5, 10, 0, 0, 0, time.UTC),
}}

var seedReservations = []reservationSeed{{
	ReservationID: "rsv_mock_002",
	Payload: checkout.ReservationState{
		Source:         "core",
		ReservationID:  "rsv_mock_002",
		Status:         "confirmed",
		Currency:       "USD",
		RequestedPts:   2000,
		ReservedPoints: 2000,
		CoveredUSD:     20,
		PayableUSD:     109,
		RulesApplied: checkout.ReservationRulesApplied{
			MinRedeemPoints:      500,
			RedemptionRate:       "100 pts = USD 1",
			MaxRedeemablePercent: 30,
			AvailablePoints:      15200,
			MaxAllowedPoints:     3870,
		},
	},
	CreatedAt: time.Date(2026, 6, 5, 10, 15, 0, 0, time.UTC),
}}

var seedOrders = []orderSeed{
	{
		OrderID: "ord_mock_002",
		Payload: orders.OrderRecord{
			Source: "core", OrderID: "ord_mock_002", ReservationID: "rsv_mock_002", Status: "placed", Currency: "USD",
			CreatedAt: time.Date(2026, 6, 5, 10, 30, 0, 0, time.UTC).Format(time.RFC3339),
			Lines: []orders.OrderLine{{
				ProductID: "prod_headphones", SKU: "SKU-HEADPHONES-001", Name: "Headphones Pro",
				Quantity: 1, UnitPriceUSD: 129, LineSubtotalUSD: 129, CategoryID: "electronics", CategoryName: "Electronics",
			}},
			Summary: orders.OrderSummary{ItemCount: 1, SubtotalUSD: 129, RequestedPoints: 2000, ReservedPoints: 2000, CoveredUSD: 20, PayableUSD: 109},
		},
		CreatedAt: time.Date(2026, 6, 5, 10, 30, 0, 0, time.UTC),
	},
	{
		OrderID: "ord_mock_001",
		Payload: orders.OrderRecord{
			Source: "core", OrderID: "ord_mock_001", ReservationID: "rsv_seed_001", Status: "placed", Currency: "USD",
			CreatedAt: time.Date(2026, 6, 4, 18, 0, 0, 0, time.UTC).Format(time.RFC3339),
			Lines: []orders.OrderLine{{
				ProductID: "prod_backpack", SKU: "SKU-BACKPACK-001", Name: "Travel Backpack",
				Quantity: 1, UnitPriceUSD: 59, LineSubtotalUSD: 59, CategoryID: "lifestyle", CategoryName: "Lifestyle",
			}},
			Summary: orders.OrderSummary{ItemCount: 1, SubtotalUSD: 59, RequestedPoints: 1500, ReservedPoints: 1500, CoveredUSD: 15, PayableUSD: 44},
		},
		CreatedAt: time.Date(2026, 6, 4, 18, 0, 0, 0, time.UTC),
	},
}

// ─── App ─────────────────────────────────────────────────────────────────────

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
	Status       string `json:"status"`
	Service      string `json:"service"`
	Storage      string `json:"storage"`
	Products     int32  `json:"products"`
	Orders       int32  `json:"orders"`
	Reservations int32  `json:"reservations"`
}

// ─── Adapters (bridge between internal packages) ──────────────────────────────

// catalogCartAdapter adapts catalog.PostgresRepo to implement cart.CatalogLookup
type catalogCartAdapter struct {
	repo *catalog.PostgresRepo
}

func (a *catalogCartAdapter) GetByID(ctx context.Context, productID string) (cart.CatalogProduct, error) {
	p, err := a.repo.GetByID(ctx, productID)
	if err != nil {
		return cart.CatalogProduct{}, err
	}
	return cart.CatalogProduct{
		ProductID:    p.ProductID,
		Name:         p.Name,
		CategoryID:   p.CategoryID,
		CategoryName: p.CategoryName,
		PriceUSD:     p.PriceUSD,
	}, nil
}

// catalogCheckoutAdapter adapts catalog.PostgresRepo to implement checkout.CatalogLookup
type catalogCheckoutAdapter struct {
	repo *catalog.PostgresRepo
}

func (a *catalogCheckoutAdapter) GetByID(ctx context.Context, productID string) (checkout.CatalogProduct, error) {
	p, err := a.repo.GetByID(ctx, productID)
	if err != nil {
		return checkout.CatalogProduct{}, err
	}
	return checkout.CatalogProduct{
		ProductID:    p.ProductID,
		Name:         p.Name,
		CategoryID:   p.CategoryID,
		CategoryName: p.CategoryName,
		PriceUSD:     p.PriceUSD,
	}, nil
}

// catalogOrdersAdapter adapts catalog.PostgresRepo to implement orders.CatalogLookup
type catalogOrdersAdapter struct {
	repo *catalog.PostgresRepo
}

func (a *catalogOrdersAdapter) GetProductByID(ctx context.Context, productID string) (orders.CatalogProductSnapshot, error) {
	p, err := a.repo.GetByID(ctx, productID)
	if err != nil {
		return orders.CatalogProductSnapshot{}, err
	}
	return orders.CatalogProductSnapshot{
		ProductID:    p.ProductID,
		Name:         p.Name,
		CategoryID:   p.CategoryID,
		CategoryName: p.CategoryName,
		PriceUSD:     p.PriceUSD,
	}, nil
}

// checkoutOrdersAdapter adapts checkout.PostgresRepo to implement orders.ReservationLookup
type checkoutOrdersAdapter struct {
	repo *checkout.PostgresRepo
}

func (a *checkoutOrdersAdapter) GetReservationByID(ctx context.Context, reservationID string) (orders.ReservationSnapshot, error) {
	r, err := a.repo.GetByID(ctx, reservationID)
	if err != nil {
		return orders.ReservationSnapshot{}, err
	}
	return orders.ReservationSnapshot{
		ReservationID:  r.ReservationID,
		Status:         r.Status,
		RequestedPts:   r.RequestedPts,
		ReservedPoints: r.ReservedPoints,
		CoveredUSD:     r.CoveredUSD,
	}, nil
}

// ─── Routes ───────────────────────────────────────────────────────────────────

func (a *app) routes() http.Handler {
	// catalog
	catalogRepo := catalog.NewPostgresRepo(a.db)
	listProductsUC := catalog.NewListProductsUseCase(catalogRepo)
	catalogH := catalog.NewHandler(listProductsUC)

	// cart
	cartRepo := cart.NewPostgresRepo(a.db)
	cartH := cart.NewHandler(
		cart.NewListQuotesUseCase(cartRepo),
		cart.NewCreateQuoteUseCase(cartRepo, &catalogCartAdapter{repo: catalogRepo}),
	)

	// checkout
	checkoutRepo := checkout.NewPostgresRepo(a.db)
	checkoutH := checkout.NewHandler(
		checkout.NewCreateReservationUseCase(checkoutRepo, &catalogCheckoutAdapter{repo: catalogRepo}),
		checkout.NewListReservationsUseCase(checkoutRepo),
		checkout.NewReservationActionUseCase(checkoutRepo),
	)

	// orders
	ordersRepo := orders.NewPostgresRepo(a.db)
	ordersH := orders.NewHandler(
		orders.NewListOrdersUseCase(ordersRepo),
		orders.NewGetOrderByIDUseCase(ordersRepo),
		orders.NewPlaceOrderUseCase(ordersRepo, &checkoutOrdersAdapter{repo: checkoutRepo}, &catalogOrdersAdapter{repo: catalogRepo}),
		pointsclient.NotifyAccrual,
		pointsclient.NotifyRedemption,
	)

	mux := http.NewServeMux()
	mux.Handle("/metrics", promhttp.HandlerFor(shared.MetricsRegistry, promhttp.HandlerOpts{}))
	mux.HandleFunc("/health", a.handleHealth)
	mux.HandleFunc("/v1/catalog/products", catalogH.HandleListProducts)
	mux.HandleFunc("/v1/cart/quotes", cartH.Handle)
	mux.HandleFunc("/v1/reservations", checkoutH.HandleReservations)
	mux.HandleFunc("/v1/reservations/", checkoutH.HandleReservationAction)
	mux.HandleFunc("/v1/orders", ordersH.HandleOrders)
	mux.HandleFunc("/v1/orders/", ordersH.HandleGetOrderByID)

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
		shared.CoreHTTPRequestsTotal.With(labels).Inc()
		shared.CoreHTTPRequestDurationSeconds.With(labels).Observe(time.Since(startedAt).Seconds())
	})
}

// ─── Helpers ─────────────────────────────────────────────────────────────────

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

// ─── Health ───────────────────────────────────────────────────────────────────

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
			shared.WriteJSON(response, http.StatusInternalServerError, map[string]any{"status": "error", "service": "loyalty-core-ecommerce", "message": "database_unavailable"})
			return
		}
	}
	shared.WriteJSON(response, http.StatusOK, result)
}

// ─── DB init + seed ───────────────────────────────────────────────────────────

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
		ON CONFLICT (product_id) DO UPDATE SET name = EXCLUDED.name, category_id = EXCLUDED.category_id, category_name = EXCLUDED.category_name, price_usd = EXCLUDED.price_usd, points_from = EXCLUDED.points_from, eligibility_tag = EXCLUDED.eligibility_tag`,
			product.ProductID, product.Name, product.CategoryID, product.CategoryName, product.PriceUSD, product.PointsFrom, product.EligibilityTag, time.Now().UTC()); err != nil {
			return err
		}
	}
	for _, quote := range seedQuotes {
		payload, _ := json.Marshal(quote.Payload)
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_cart_quotes (quote_id, payload, created_at) VALUES ($1,$2::jsonb,$3) ON CONFLICT (quote_id) DO UPDATE SET payload = EXCLUDED.payload`,
			quote.QuoteID, string(payload), quote.CreatedAt); err != nil {
			return err
		}
	}
	for _, reservation := range seedReservations {
		payload, _ := json.Marshal(reservation.Payload)
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_reservation_snapshots (reservation_id, payload, created_at) VALUES ($1,$2::jsonb,$3) ON CONFLICT (reservation_id) DO UPDATE SET payload = EXCLUDED.payload`,
			reservation.ReservationID, string(payload), reservation.CreatedAt); err != nil {
			return err
		}
	}
	for _, order := range seedOrders {
		payload, _ := json.Marshal(order.Payload)
		if _, err := a.db.Exec(ctx, `INSERT INTO ecommerce_order_snapshots (order_id, payload, created_at) VALUES ($1,$2::jsonb,$3) ON CONFLICT (order_id) DO UPDATE SET payload = EXCLUDED.payload`,
			order.OrderID, string(payload), order.CreatedAt); err != nil {
			return err
		}
	}
	return nil
}

// ─── Main ─────────────────────────────────────────────────────────────────────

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

	application := &app{db: pool}
	if err := application.initDB(ctx); err != nil {
		log.Fatalf("Failed to initialize database: %v", err)
	}

	server := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		Handler:           application.routes(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		shared.LogEvent("service.started", shared.LogFields{"port": port, "storage": "postgres"})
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
