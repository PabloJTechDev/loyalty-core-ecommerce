package orders

import "context"

type QuoteLine struct {
	ProductID       string  `json:"productId"`
	Quantity        int     `json:"quantity"`
	UnitPriceUSD    float64 `json:"unitPriceUsd"`
	LineSubtotalUSD float64 `json:"lineSubtotalUsd"`
}

type OrderLine struct {
	ProductID       string  `json:"productId"`
	SKU             string  `json:"sku"`
	Name            string  `json:"name"`
	Quantity        int     `json:"quantity"`
	UnitPriceUSD    float64 `json:"unitPriceUsd"`
	LineSubtotalUSD float64 `json:"lineSubtotalUsd"`
	CategoryID      string  `json:"categoryId"`
	CategoryName    string  `json:"categoryName"`
}

type OrderSummary struct {
	ItemCount       int     `json:"itemCount"`
	SubtotalUSD     float64 `json:"subtotalUsd"`
	RequestedPoints int     `json:"requestedPoints"`
	ReservedPoints  int     `json:"reservedPoints"`
	CoveredUSD      float64 `json:"coveredUsd"`
	PayableUSD      float64 `json:"payableUsd"`
}

type OrderRecord struct {
	Source        string      `json:"source,omitempty"`
	OrderID       string      `json:"orderId"`
	ReservationID string      `json:"reservationId"`
	Status        string      `json:"status"`
	Currency      string      `json:"currency"`
	CreatedAt     string      `json:"createdAt"`
	Lines         []OrderLine `json:"lines"`
	Summary       OrderSummary `json:"summary"`
	Message       string      `json:"message,omitempty"`
}

type PlaceOrderRequest struct {
	CustomerID      string      `json:"customerId"`
	ReservationID   string      `json:"reservationId"`
	Items           []QuoteLine `json:"items"`
	Lines           []QuoteLine `json:"lines"`
	RequestedPoints *int        `json:"requestedPoints,omitempty"`
	ReservedPoints  *int        `json:"reservedPoints,omitempty"`
	CoveredUSD      *float64    `json:"coveredUsd,omitempty"`
	PayableUSD      *float64    `json:"payableUsd,omitempty"`
}

// IRepository is the orders repository interface
type IRepository interface {
	ListOrders(ctx context.Context) ([]OrderRecord, error)
	GetByID(ctx context.Context, orderID string) (OrderRecord, error)
	Save(ctx context.Context, order OrderRecord) error
	CountByReservationID(ctx context.Context, reservationID string) (int, error)
}

// reservationReader is a local interface to avoid importing the checkout package
type reservationReader interface {
	GetReservationByID(ctx context.Context, reservationID string) (ReservationSnapshot, error)
}

// catalogReader is a local interface to avoid importing the catalog package
type catalogReader interface {
	GetProductByID(ctx context.Context, productID string) (CatalogProductSnapshot, error)
}

// ReservationSnapshot holds the minimal reservation data orders needs
type ReservationSnapshot struct {
	ReservationID  string
	Status         string
	RequestedPts   int
	ReservedPoints int
	CoveredUSD     float64
}

// CatalogProductSnapshot holds the minimal product data orders needs
type CatalogProductSnapshot struct {
	ProductID    string
	Name         string
	CategoryID   string
	CategoryName string
	PriceUSD     float64
}

// ReservationLookup is the interface orders uses to look up reservations
type ReservationLookup interface {
	GetReservationByID(ctx context.Context, reservationID string) (ReservationSnapshot, error)
}

// CatalogLookup is the interface orders uses to look up products
type CatalogLookup interface {
	GetProductByID(ctx context.Context, productID string) (CatalogProductSnapshot, error)
}
