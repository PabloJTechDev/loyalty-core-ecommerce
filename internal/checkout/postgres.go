package checkout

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

func (r *PostgresRepo) ListReservations(ctx context.Context) ([]ReservationState, error) {
	rows, err := r.db.Query(ctx, `SELECT payload FROM ecommerce_reservation_snapshots ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	items := make([]ReservationState, 0)
	for rows.Next() {
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		reservation, err := shared.DecodePayload[ReservationState](payload)
		if err != nil {
			return nil, err
		}
		items = append(items, reservation)
	}
	return items, rows.Err()
}

func (r *PostgresRepo) GetByID(ctx context.Context, reservationID string) (ReservationState, error) {
	var payloadBytes []byte
	err := r.db.QueryRow(ctx, `SELECT payload FROM ecommerce_reservation_snapshots WHERE reservation_id = $1`, reservationID).Scan(&payloadBytes)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ReservationState{}, pgx.ErrNoRows
		}
		return ReservationState{}, err
	}
	return shared.DecodePayload[ReservationState](payloadBytes)
}

func (r *PostgresRepo) Save(ctx context.Context, reservation ReservationState) error {
	body, err := json.Marshal(reservation)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx,
		`INSERT INTO ecommerce_reservation_snapshots (reservation_id, payload, created_at) VALUES ($1,$2::jsonb,NOW()) ON CONFLICT (reservation_id) DO UPDATE SET payload = EXCLUDED.payload`,
		reservation.ReservationID, string(body),
	)
	return err
}

func (r *PostgresRepo) Update(ctx context.Context, reservation ReservationState) error {
	body, err := json.Marshal(reservation)
	if err != nil {
		return err
	}
	_, err = r.db.Exec(ctx,
		`UPDATE ecommerce_reservation_snapshots SET payload = $2::jsonb WHERE reservation_id = $1`,
		reservation.ReservationID, string(body),
	)
	return err
}
