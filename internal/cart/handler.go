package cart

import (
	"context"
	"net/http"
	"time"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
)

type Handler struct {
	listQuotes  *ListQuotesUseCase
	createQuote *CreateQuoteUseCase
}

func NewHandler(listQuotes *ListQuotesUseCase, createQuote *CreateQuoteUseCase) *Handler {
	return &Handler{listQuotes: listQuotes, createQuote: createQuote}
}

// Handle dispatches GET/POST on /v1/cart/quotes
func (h *Handler) Handle(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		h.handleListQuotes(w, r)
	case http.MethodPost:
		h.handleCreateQuote(w, r)
	default:
		shared.WriteJSON(w, http.StatusNotFound, map[string]string{"status": "not_found", "path": r.URL.Path})
	}
}

func (h *Handler) handleListQuotes(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	items, err := h.listQuotes.Execute(ctx)
	if err != nil {
		shared.WriteJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	shared.WriteJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}

func (h *Handler) handleCreateQuote(w http.ResponseWriter, r *http.Request) {
	type requestBody struct {
		Items []QuoteLine `json:"items"`
		Lines []QuoteLine `json:"lines"`
	}
	var payload requestBody
	if err := shared.DecodeJSONBody(r, &payload); err != nil {
		shared.WriteJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": "invalid_payload"})
		return
	}
	items := payload.Items
	if len(items) == 0 {
		items = payload.Lines
	}

	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()

	quote, _, err := h.createQuote.Execute(ctx, items)
	if err != nil {
		shared.WriteJSON(w, http.StatusBadRequest, map[string]string{"status": "error", "message": err.Error()})
		return
	}
	shared.WriteJSON(w, http.StatusCreated, map[string]any{"total": 1, "items": []Quote{quote}})
}
