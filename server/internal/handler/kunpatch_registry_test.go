package handler

import (
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestKunMountRunsRegisteredInOrder(t *testing.T) {
	var got []int
	const scope KunRouteScope = "test-scope"
	KunRegisterRoutes(scope, func(r chi.Router, h *Handler, d KunRouteDeps) { got = append(got, 1) })
	KunRegisterRoutes(scope, func(r chi.Router, h *Handler, d KunRouteDeps) { got = append(got, 2) })
	(&Handler{}).KunMount(scope, chi.NewRouter(), KunRouteDeps{})
	if len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Fatalf("mount order = %v", got)
	}
}
