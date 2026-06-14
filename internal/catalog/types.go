package catalog

import "context"

type Product struct {
	ProductID      string  `json:"productId"`
	Name           string  `json:"name"`
	CategoryID     string  `json:"categoryId"`
	CategoryName   string  `json:"categoryName"`
	PriceUSD       float64 `json:"priceUsd"`
	PointsFrom     int     `json:"pointsFrom"`
	EligibilityTag string  `json:"eligibilityTag"`
}

type IRepository interface {
	ListProducts(ctx context.Context) ([]Product, error)
	GetByID(ctx context.Context, productID string) (Product, error)
}
