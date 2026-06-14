package checkout

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
)

type Handler struct {
	createReservation *CreateReservationUseCase
	listReservations  *ListReservationsUseCase
	reservationAction *ReservationActionUseCase
}

func NewHandler(
	createReservation *CreateReservationUseCase,
	listReservations *ListReservationsUseCase,
	reservationAction *ReservationActionUseCase,
) *Handler {
	return &Handler{
		createReservation: createReservation,
		listReservations:  listReservations,
		reservationAction: reservationAction,
	}
}

// HandleReservations dispatches GET/POST on /v1/reservations
func (h *Handler) HandleReservations(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleListReservations(w, r)
	case http.MethodPost:
		h.handleCreateReservation(w, r)
	default:
		shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
	}
}

// HandleReservationAction handles POST /v1/reservations/{id}/{action}
func (h *Handler) HandleReservationAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/v1/reservations/")
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) != 2 {
		shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
		return
	}
	reservationID, action := parts[0], parts[1]

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	reservation, err := h.reservationAction.Execute(ctx, reservationID, action)
	if err != nil {
		errMsg := err.Error()
		if strings.HasPrefix(errMsg, "not_found:") {
			msg := strings.TrimPrefix(errMsg, "not_found:")
			if msg == reservationID {
				shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "reservationId": reservationID})
			} else {
				shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
			}
			return
		}
		if strings.HasPrefix(errMsg, "already_confirmed:") || strings.HasPrefix(errMsg, "already_cancelled:") {
			idx := strings.Index(errMsg, ":")
			shared.WriteJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": errMsg[idx+1:]})
			return
		}
		shared.WriteJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	shared.WriteJSON(w, http.StatusCreated, reservation)
}

func (h *Handler) handleListReservations(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	items, err := h.listReservations.Execute(ctx)
	if err != nil {
		shared.WriteJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	shared.WriteJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

func (h *Handler) handleCreateReservation(w http.ResponseWriter, r *http.Request) {
	var payload ReserveRequest
	if err := shared.DecodeJSONBody(r, &payload); err != nil {
		shared.WriteJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "invalid_payload"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	reservation, err := h.createReservation.Execute(ctx, payload)
	if err != nil {
		shared.WriteJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": err.Error()})
		return
	}
	shared.WriteJSON(w, http.StatusCreated, reservation)
}
