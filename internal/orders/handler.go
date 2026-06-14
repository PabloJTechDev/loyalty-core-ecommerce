package orders

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
)

type Handler struct {
	listOrders    *ListOrdersUseCase
	getOrderByID  *GetOrderByIDUseCase
	placeOrder    *PlaceOrderUseCase
	notifyAccrual func(customerID, orderID string, subtotalUSD float64)
	notifyRedeem  func(customerID, orderID string, redeemedPoints int)
}

func NewHandler(
	listOrders *ListOrdersUseCase,
	getOrderByID *GetOrderByIDUseCase,
	placeOrder *PlaceOrderUseCase,
	notifyAccrual func(customerID, orderID string, subtotalUSD float64),
	notifyRedeem func(customerID, orderID string, redeemedPoints int),
) *Handler {
	return &Handler{
		listOrders:    listOrders,
		getOrderByID:  getOrderByID,
		placeOrder:    placeOrder,
		notifyAccrual: notifyAccrual,
		notifyRedeem:  notifyRedeem,
	}
}

// HandleOrders dispatches GET/POST on /v1/orders
func (h *Handler) HandleOrders(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleListOrders(w, r)
	case http.MethodPost:
		h.handleCreateOrder(w, r)
	default:
		shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
	}
}

// HandleGetOrderByID handles GET /v1/orders/{id}
func (h *Handler) HandleGetOrderByID(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
		return
	}
	orderID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/v1/orders/"))
	if orderID == "" || strings.Contains(orderID, "/") {
		shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	order, err := h.getOrderByID.Execute(ctx, orderID)
	if err != nil {
		errMsg := err.Error()
		if strings.HasPrefix(errMsg, "not_found:") {
			shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "orderId": orderID})
			return
		}
		shared.WriteJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	shared.WriteJSON(w, http.StatusOK, order)
}

func (h *Handler) handleListOrders(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	items, err := h.listOrders.Execute(ctx)
	if err != nil {
		shared.WriteJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	shared.WriteJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

func (h *Handler) handleCreateOrder(w http.ResponseWriter, r *http.Request) {
	var payload PlaceOrderRequest
	if err := shared.DecodeJSONBody(r, &payload); err != nil {
		shared.WriteJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "invalid_payload"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	order, err := h.placeOrder.Execute(ctx, payload)
	if err != nil {
		errMsg := err.Error()
		switch {
		case strings.Contains(errMsg, "not_found") || strings.Contains(errMsg, "not found"):
			shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "reservationId": payload.ReservationID})
		case strings.Contains(errMsg, "reservationId is required") ||
			strings.Contains(errMsg, "must be confirmed") ||
			strings.Contains(errMsg, "already placed") ||
			strings.Contains(errMsg, "At least one"):
			shared.WriteJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": errMsg})
		default:
			shared.WriteJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		}
		return
	}

	shared.WriteJSON(w, http.StatusCreated, order)

	// Notify core-points asynchronously
	if h.notifyAccrual != nil {
		go h.notifyAccrual(payload.CustomerID, order.OrderID, order.Summary.SubtotalUSD)
	}
	if h.notifyRedeem != nil {
		go h.notifyRedeem(payload.CustomerID, order.OrderID, order.Summary.ReservedPoints)
	}
}
