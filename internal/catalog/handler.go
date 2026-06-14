package catalog

import (
	"context"
	"net/http"
	"time"

	"github.com/PabloJTechDev/loyalty-core-ecommerce/internal/shared"
)

type Handler struct {
	listProducts *ListProductsUseCase
}

func NewHandler(listProducts *ListProductsUseCase) *Handler {
	return &Handler{listProducts: listProducts}
}

func (h *Handler) HandleListProducts(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	items, err := h.listProducts.Execute(ctx)
	if err != nil {
		shared.WriteJSON(w, http.StatusInternalServerError, map[string]string{"status": "error", "message": "database_unavailable"})
		return
	}
	shared.WriteJSON(w, http.StatusOK, map[string]any{"total": len(items), "items": items})
}
