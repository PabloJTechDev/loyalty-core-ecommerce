package orders

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
	"github.com/jackc/pgx/v5"
)

// ListOrdersUseCase lists all orders
type ListOrdersUseCase struct {
	repo IRepository
}

func NewListOrdersUseCase(repo IRepository) *ListOrdersUseCase {
	return &ListOrdersUseCase{repo: repo}
}

func (uc *ListOrdersUseCase) Execute(ctx context.Context) ([]OrderRecord, error) {
	return uc.repo.ListOrders(ctx)
}

// GetOrderByIDUseCase fetches a single order by ID
type GetOrderByIDUseCase struct {
	repo IRepository
}

func NewGetOrderByIDUseCase(repo IRepository) *GetOrderByIDUseCase {
	return &GetOrderByIDUseCase{repo: repo}
}

func (uc *GetOrderByIDUseCase) Execute(ctx context.Context, orderID string) (OrderRecord, error) {
	order, err := uc.repo.GetByID(ctx, orderID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OrderRecord{}, fmt.Errorf("not_found:%s", orderID)
		}
		return OrderRecord{}, err
	}
	return order, nil
}

// PlaceOrderUseCase places a new order
type PlaceOrderUseCase struct {
	repo         IRepository
	reservations ReservationLookup
	catalog      CatalogLookup
}

func NewPlaceOrderUseCase(repo IRepository, reservations ReservationLookup, catalog CatalogLookup) *PlaceOrderUseCase {
	return &PlaceOrderUseCase{repo: repo, reservations: reservations, catalog: catalog}
}

func (uc *PlaceOrderUseCase) Execute(ctx context.Context, payload PlaceOrderRequest) (OrderRecord, error) {
	if strings.TrimSpace(payload.ReservationID) == "" {
		return OrderRecord{}, errors.New("reservationId is required before placing an order.")
	}

	reservation, err := uc.reservations.GetReservationByID(ctx, payload.ReservationID)
	if err != nil {
		return OrderRecord{}, err
	}
	if reservation.Status != "confirmed" {
		return OrderRecord{}, fmt.Errorf("Reservation %s must be confirmed before placing an order.", payload.ReservationID)
	}

	existing, err := uc.repo.CountByReservationID(ctx, payload.ReservationID)
	if err != nil {
		return OrderRecord{}, err
	}
	if existing > 0 {
		return OrderRecord{}, fmt.Errorf("Order already placed for reservation %s.", payload.ReservationID)
	}

	items := payload.Items
	if len(items) == 0 {
		items = payload.Lines
	}
	if len(items) == 0 {
		return OrderRecord{}, errors.New("At least one order line is required before placing an order.")
	}

	mappedLines, subtotalUsd, err := uc.mapOrderLines(ctx, items)
	if err != nil {
		return OrderRecord{}, err
	}

	requestedPoints := reservation.RequestedPts
	if payload.RequestedPoints != nil {
		requestedPoints = shared.MaxInt(0, *payload.RequestedPoints)
	}
	reservedPoints := reservation.ReservedPoints
	if payload.ReservedPoints != nil {
		reservedPoints = shared.MaxInt(0, *payload.ReservedPoints)
	}
	coveredUsd := reservation.CoveredUSD
	if payload.CoveredUSD != nil {
		coveredUsd = shared.RoundUSD(*payload.CoveredUSD)
	}
	payableUsd := shared.RoundUSD(math.Max(0, subtotalUsd-coveredUsd))
	if payload.PayableUSD != nil {
		payableUsd = shared.RoundUSD(*payload.PayableUSD)
	}

	order := OrderRecord{
		Source:        "core",
		OrderID:       fmt.Sprintf("ord_%d", time.Now().UnixNano()),
		ReservationID: payload.ReservationID,
		Status:        "placed",
		Currency:      "USD",
		CreatedAt:     time.Now().UTC().Format(time.RFC3339),
		Lines:         mappedLines,
		Summary: OrderSummary{
			ItemCount:       totalQuantity(mappedLines),
			SubtotalUSD:     subtotalUsd,
			RequestedPoints: requestedPoints,
			ReservedPoints:  reservedPoints,
			CoveredUSD:      coveredUsd,
			PayableUSD:      payableUsd,
		},
		Message: "Order placed successfully using the core ecommerce order flow.",
	}

	if err := uc.repo.Save(ctx, order); err != nil {
		return OrderRecord{}, err
	}
	return order, nil
}

func (uc *PlaceOrderUseCase) mapOrderLines(ctx context.Context, items []QuoteLine) ([]OrderLine, float64, error) {
	if len(items) == 0 {
		return nil, 0, errors.New("Cart is empty. Add at least one item before reserving points.")
	}
	mapped := make([]OrderLine, 0, len(items))
	subtotal := 0.0
	for _, item := range items {
		if item.Quantity <= 0 {
			continue
		}
		product, err := uc.catalog.GetProductByID(ctx, item.ProductID)
		if err != nil {
			return nil, 0, err
		}
		lineSubtotal := shared.RoundUSD(product.PriceUSD * float64(item.Quantity))
		subtotal += lineSubtotal
		mapped = append(mapped, OrderLine{
			ProductID:       product.ProductID,
			SKU:             fmt.Sprintf("SKU-%s", strings.ToUpper(strings.ReplaceAll(product.ProductID, "prod_", ""))),
			Name:            product.Name,
			Quantity:        item.Quantity,
			UnitPriceUSD:    product.PriceUSD,
			LineSubtotalUSD: lineSubtotal,
			CategoryID:      product.CategoryID,
			CategoryName:    product.CategoryName,
		})
	}
	if len(mapped) == 0 {
		return nil, 0, errors.New("Cart is empty. Add at least one item before reserving points.")
	}
	return mapped, shared.RoundUSD(subtotal), nil
}

func totalQuantity(lines []OrderLine) int {
	total := 0
	for _, line := range lines {
		total += line.Quantity
	}
	return total
}
