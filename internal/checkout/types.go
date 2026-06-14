package checkout

import "context"

type QuoteLine struct {
	ProductID       string  `json:"productId"`
	Quantity        int     `json:"quantity"`
	UnitPriceUSD    float64 `json:"unitPriceUsd"`
	LineSubtotalUSD float64 `json:"lineSubtotalUsd"`
}

type ReservationRulesApplied struct {
	MinRedeemPoints      int    `json:"minRedeemPoints"`
	RedemptionRate       string `json:"redemptionRate"`
	MaxRedeemablePercent int    `json:"maxRedeemablePercent"`
	AvailablePoints      int    `json:"availablePoints"`
	MaxAllowedPoints     int    `json:"maxAllowedPoints"`
}

type ReservationState struct {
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
	RulesApplied   ReservationRulesApplied `json:"rulesApplied"`
}

type ReserveRequest struct {
	Items           []QuoteLine `json:"items"`
	Lines           []QuoteLine `json:"lines"`
	RequestedPoints *int        `json:"requestedPoints,omitempty"`
	AppliedPoints   *int        `json:"appliedPoints,omitempty"`
	AvailablePoints *int        `json:"availablePoints,omitempty"`
}

// IRepository is the checkout/reservation repository interface
type IRepository interface {
	ListReservations(ctx context.Context) ([]ReservationState, error)
	GetByID(ctx context.Context, reservationID string) (ReservationState, error)
	Save(ctx context.Context, reservation ReservationState) error
	Update(ctx context.Context, reservation ReservationState) error
}

// CatalogProduct is the minimal product data checkout needs (local interface to avoid import cycle)
type CatalogProduct struct {
	ProductID    string
	Name         string
	CategoryID   string
	CategoryName string
	PriceUSD     float64
}

// CatalogLookup allows checkout to look up products without importing catalog package
type CatalogLookup interface {
	GetByID(ctx context.Context, productID string) (CatalogProduct, error)
}
