package cart

import "context"

type QuoteLine struct {
	ProductID       string  `json:"productId"`
	Quantity        int     `json:"quantity"`
	UnitPriceUSD    float64 `json:"unitPriceUsd"`
	LineSubtotalUSD float64 `json:"lineSubtotalUsd"`
}

type Quote struct {
	Currency                   string      `json:"currency"`
	ItemCount                  int         `json:"itemCount"`
	SubtotalUSD                float64     `json:"subtotalUsd"`
	MaxRedeemablePoints        int         `json:"maxRedeemablePoints"`
	PayableUSDAfterMaxRedemion float64     `json:"payableUsdAfterMaxRedemption"`
	Items                      []QuoteLine `json:"items"`
}

type IRepository interface {
	ListQuotes(ctx context.Context) ([]Quote, error)
	SaveQuote(ctx context.Context, quoteID string, quote Quote) error
}
