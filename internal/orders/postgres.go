package orders

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type PostgresRepo struct {
	db *pgxpool.Pool
}

func NewPostgresRepo(db *pgxpool.Pool) *PostgresRepo {
	return &PostgresRepo{db: db}
}

func (r *PostgresRepo) ListOrders(ctx context.Context) ([]OrderRecord, error) {
	rows, err := r.db.Query(ctx, `SELECT payload FROM ecommerce_order_snapshots ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]OrderRecord, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		order, err := shared.DecodePayload[OrderRecord](payload)
		if err != nil {
			return nil, err
		}
		items = append(items, order)
	}
	return items, rows.Err()
}

func (r *PostgresRepo) GetByID(ctx context.Context, orderID string) (OrderRecord, error) {
	var payloadBytes []byte
	err := r.db.QueryRow(ctx, `SELECT payload FROM ecommerce_order_snapshots WHERE order_id = $1`, orderID).Scan(&payloadBytes)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OrderRecord{}, pgx.ErrNoRows
		}
		return OrderRecord{}, err
	}
	return shared.DecodePayload[OrderRecord](payloadBytes)
}

func (r *PostgresRepo) Save(ctx context.Context, order OrderRecord) error {
	body, err := json.Marshal(order)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx,
		`INSERT INTO ecommerce_order_snapshots (order_id, payload, created_at) VALUES ($1,$2::jsonb,NOW())`,
		order.OrderID, string(body),
	)
	return err
}

func (r *PostgresRepo) CountByReservationID(ctx context.Context, reservationID string) (int, error) {
	var count int
	err := r.db.QueryRow(ctx, `SELECT COUNT(*)::int FROM ecommerce_order_snapshots WHERE (payload->>'reservationId') = $1`, reservationID).Scan(&count)
	return count, err
}
