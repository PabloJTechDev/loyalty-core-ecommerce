package cart

import (
	"context"
	"encoding/json"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepo struct {
	db *pgxpool.Pool
}

func NewPostgresRepo(db *pgxpool.Pool) *PostgresRepo {
	return &PostgresRepo{db: db}
}

func (r *PostgresRepo) ListQuotes(ctx context.Context) ([]Quote, error) {
	rows, err := r.db.Query(ctx, `SELECT payload FROM ecommerce_cart_quotes ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]Quote, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		quote, err := shared.DecodePayload[Quote](payload)
		if err != nil {
			return nil, err
		}
		items = append(items, quote)
	}
	return items, rows.Err()
}

func (r *PostgresRepo) SaveQuote(ctx context.Context, quoteID string, quote Quote) error {
	body, err := json.Marshal(quote)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx, `INSERT INTO ecommerce_cart_quotes (quote_id, payload, created_at) VALUES ($1,$2::jsonb,NOW())`, quoteID, string(body))
	return err
}
