package catalog

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepo struct {
	db *pgxpool.Pool
}

func NewPostgresRepo(db *pgxpool.Pool) *PostgresRepo {
	return &PostgresRepo{db: db}
}

func (r *PostgresRepo) ListProducts(ctx context.Context) ([]Product, error) {
	rows, err := r.db.Query(ctx, `SELECT product_id, name, category_id, category_name, price_usd, points_from, eligibility_tag FROM ecommerce_catalog_products ORDER BY category_name ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Product, 0)
	for rows.Next() {
		var item Product
		if err := rows.Scan(&item.ProductID, &item.Name, &item.CategoryID, &item.CategoryName, &item.PriceUSD, &item.PointsFrom, &item.EligibilityTag); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (r *PostgresRepo) GetByID(ctx context.Context, productID string) (Product, error) {
	var product Product
	err := r.db.QueryRow(ctx,
		`SELECT product_id, name, category_id, category_name, price_usd, points_from, eligibility_tag FROM ecommerce_catalog_products WHERE product_id = $1`,
		productID,
	).Scan(&product.ProductID, &product.Name, &product.CategoryID, &product.CategoryName, &product.PriceUSD, &product.PointsFrom, &product.EligibilityTag)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return Product{}, fmt.Errorf("Ecommerce product %s not found", productID)
		}
		return Product{}, errors.New("database_unavailable")
	}
	return product, nil
}
