package cart

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
)

const (
	storefrontMaxRedeemablePercent = 30
	storefrontRedemptionRate       = 100
)

// CatalogProduct is the minimal product data cart needs
type CatalogProduct struct {
	ProductID    string
	Name         string
	CategoryID   string
	CategoryName string
	PriceUSD     float64
}

// CatalogLookup is the interface cart uses to look up products
type CatalogLookup interface {
	GetByID(ctx context.Context, productID string) (CatalogProduct, error)
}

// ListQuotesUseCase lists all quotes from the repository
type ListQuotesUseCase struct {
	repo IRepository
}

func NewListQuotesUseCase(repo IRepository) *ListQuotesUseCase {
	return &ListQuotesUseCase{repo: repo}
}

func (uc *ListQuotesUseCase) Execute(ctx context.Context) ([]Quote, error) {
	return uc.repo.ListQuotes(ctx)
}

// CreateQuoteUseCase creates a new quote using catalog pricing
type CreateQuoteUseCase struct {
	repo    IRepository
	catalog CatalogLookup
}

func NewCreateQuoteUseCase(repo IRepository, catalog CatalogLookup) *CreateQuoteUseCase {
	return &CreateQuoteUseCase{repo: repo, catalog: catalog}
}

func (uc *CreateQuoteUseCase) Execute(ctx context.Context, items []QuoteLine) (Quote, string, error) {
	if len(items) == 0 {
		return Quote{}, "", fmt.Errorf("Cart is empty. Add at least one item before reserving points.")
	}

	mappedLines := make([]QuoteLine, 0, len(items))
	subtotal := 0.0
	itemCount := 0

	for _, item := range items {
		if item.Quantity <= 0 {
			continue
		}
		product, err := uc.catalog.GetByID(ctx, item.ProductID)
		if err != nil {
			return Quote{}, "", err
		}
		lineSubtotal := shared.RoundUSD(product.PriceUSD * float64(item.Quantity))
		subtotal += lineSubtotal
		itemCount += item.Quantity
		mappedLines = append(mappedLines, QuoteLine{
			ProductID:       product.ProductID,
			Quantity:        item.Quantity,
			UnitPriceUSD:    product.PriceUSD,
			LineSubtotalUSD: lineSubtotal,
		})
	}

	if len(mappedLines) == 0 {
		return Quote{}, "", fmt.Errorf("Cart is empty. Add at least one item before reserving points.")
	}

	subtotal = shared.RoundUSD(subtotal)
	maxRedeemableUsd := shared.RoundUSD(subtotal * (float64(storefrontMaxRedeemablePercent) / 100))
	maxRedeemablePoints := int(math.Round(maxRedeemableUsd * storefrontRedemptionRate))

	quote := Quote{
		Currency:                   "USD",
		ItemCount:                  itemCount,
		SubtotalUSD:                subtotal,
		MaxRedeemablePoints:        maxRedeemablePoints,
		PayableUSDAfterMaxRedemion: shared.RoundUSD(subtotal - maxRedeemableUsd),
		Items:                      mappedLines,
	}

	quoteID := fmt.Sprintf("quote_%d", time.Now().UnixNano())
	if err := uc.repo.SaveQuote(ctx, quoteID, quote); err != nil {
		return Quote{}, "", err
	}
	return quote, quoteID, nil
}
