package checkout

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
	"github.com/jackc/pgx/v5"
)

const (
	storefrontMinRedeemPoints      = 500
	storefrontRedemptionRate       = 100
	storefrontMaxRedeemablePercent = 30
	storefrontRedemptionRateLabel  = "100 pts = USD 1"
)

// ListReservationsUseCase lists all reservations
type ListReservationsUseCase struct {
	repo IRepository
}

func NewListReservationsUseCase(repo IRepository) *ListReservationsUseCase {
	return &ListReservationsUseCase{repo: repo}
}

func (uc *ListReservationsUseCase) Execute(ctx context.Context) ([]ReservationState, error) {
	return uc.repo.ListReservations(ctx)
}

// CreateReservationUseCase creates a new reservation
type CreateReservationUseCase struct {
	repo    IRepository
	catalog CatalogLookup
}

func NewCreateReservationUseCase(repo IRepository, catalog CatalogLookup) *CreateReservationUseCase {
	return &CreateReservationUseCase{repo: repo, catalog: catalog}
}

func (uc *CreateReservationUseCase) Execute(ctx context.Context, req ReserveRequest) (ReservationState, error) {
	items := req.Items
	if len(items) == 0 {
		items = req.Lines
	}

	// Build quote
	quote, err := uc.buildQuote(ctx, items)
	if err != nil {
		return ReservationState{}, err
	}

	availablePoints := quote.MaxRedeemablePoints
	if req.AvailablePoints != nil {
		availablePoints = shared.MaxInt(0, *req.AvailablePoints)
	}
	maxAllowedPoints := shared.MinInt(quote.MaxRedeemablePoints, availablePoints)
	requestedPoints := maxAllowedPoints
	if req.RequestedPoints != nil {
		requestedPoints = shared.MaxInt(0, *req.RequestedPoints)
	}
	if req.AppliedPoints != nil {
		requestedPoints = shared.MaxInt(0, *req.AppliedPoints)
	}

	reservedPoints := 0
	status := "rejected"
	if quote.MaxRedeemablePoints >= storefrontMinRedeemPoints &&
		requestedPoints >= storefrontMinRedeemPoints &&
		maxAllowedPoints >= storefrontMinRedeemPoints {
		reservedPoints = shared.MinInt(requestedPoints, maxAllowedPoints)
		status = "reserved"
	}

	coveredUsd := shared.RoundUSD(float64(reservedPoints) / storefrontRedemptionRate)
	payableUsd := shared.RoundUSD(math.Max(0, quote.SubtotalUSD-coveredUsd))
	reservationID := fmt.Sprintf("rsv_%d", time.Now().UnixNano())
	expiresAt := time.Now().Add(15 * time.Minute).UTC().Format(time.RFC3339)

	reservation := ReservationState{
		Source:         "core",
		ReservationID:  reservationID,
		Status:         status,
		Currency:       "USD",
		RequestedPts:   requestedPoints,
		ReservedPoints: reservedPoints,
		CoveredUSD:     coveredUsd,
		PayableUSD:     payableUsd,
		RulesApplied: ReservationRulesApplied{
			MinRedeemPoints:      storefrontMinRedeemPoints,
			RedemptionRate:       storefrontRedemptionRateLabel,
			MaxRedeemablePercent: storefrontMaxRedeemablePercent,
			AvailablePoints:      availablePoints,
			MaxAllowedPoints:     maxAllowedPoints,
		},
	}
	if status == "reserved" {
		reservation.ExpiresAt = &expiresAt
		reservation.Message = "Points reserved successfully using the core ecommerce reservation flow."
	} else {
		reservation.Message = fmt.Sprintf("At least %d points must be applied and available before reserving.", storefrontMinRedeemPoints)
	}

	if err := uc.repo.Save(ctx, reservation); err != nil {
		return ReservationState{}, err
	}
	return reservation, nil
}

// quoteResult is an internal struct for buildQuote
type quoteResult struct {
	SubtotalUSD         float64
	MaxRedeemablePoints int
}

func (uc *CreateReservationUseCase) buildQuote(ctx context.Context, items []QuoteLine) (quoteResult, error) {
	if len(items) == 0 {
		return quoteResult{}, errors.New("Cart is empty. Add at least one item before reserving points.")
	}
	subtotal := 0.0
	hasItems := false
	for _, item := range items {
		if item.Quantity <= 0 {
			continue
		}
		product, err := uc.catalog.GetByID(ctx, item.ProductID)
		if err != nil {
			return quoteResult{}, err
		}
		lineSubtotal := shared.RoundUSD(product.PriceUSD * float64(item.Quantity))
		subtotal += lineSubtotal
		hasItems = true
	}
	if !hasItems {
		return quoteResult{}, errors.New("Cart is empty. Add at least one item before reserving points.")
	}
	subtotal = shared.RoundUSD(subtotal)
	maxRedeemableUsd := shared.RoundUSD(subtotal * (float64(storefrontMaxRedeemablePercent) / 100))
	maxRedeemablePoints := int(math.Round(maxRedeemableUsd * storefrontRedemptionRate))
	return quoteResult{SubtotalUSD: subtotal, MaxRedeemablePoints: maxRedeemablePoints}, nil
}

// ReservationActionUseCase handles confirm/cancel actions on existing reservations
type ReservationActionUseCase struct {
	repo IRepository
}

func NewReservationActionUseCase(repo IRepository) *ReservationActionUseCase {
	return &ReservationActionUseCase{repo: repo}
}

func (uc *ReservationActionUseCase) Execute(ctx context.Context, reservationID, action string) (ReservationState, error) {
	reservation, err := uc.repo.GetByID(ctx, reservationID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ReservationState{}, fmt.Errorf("not_found:%s", reservationID)
		}
		return ReservationState{}, err
	}

	switch action {
	case "confirm":
		if reservation.Status == "confirmed" {
			return ReservationState{}, fmt.Errorf("already_confirmed:Reservation %s is already confirmed.", reservationID)
		}
		if reservation.Status == "cancelled" {
			return ReservationState{}, fmt.Errorf("already_cancelled:Reservation %s is already cancelled and cannot be confirmed.", reservationID)
		}
		reservation.Status = "confirmed"
		reservation.ExpiresAt = nil
		reservation.Message = "Reservation confirmed successfully using the core ecommerce reservation flow."
	case "cancel":
		if reservation.Status == "cancelled" {
			return ReservationState{}, fmt.Errorf("already_cancelled:Reservation %s is already cancelled.", reservationID)
		}
		if reservation.Status == "confirmed" {
			return ReservationState{}, fmt.Errorf("already_confirmed:Reservation %s is already confirmed and cannot be cancelled.", reservationID)
		}
		reservation.Status = "cancelled"
		reservation.ExpiresAt = nil
		reservation.Message = "Reservation cancelled successfully using the core ecommerce reservation flow."
	default:
		return ReservationState{}, fmt.Errorf("not_found:unknown action %s", action)
	}

	if err := uc.repo.Update(ctx, reservation); err != nil {
		return ReservationState{}, err
	}
	return reservation, nil
}
