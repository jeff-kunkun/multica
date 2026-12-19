package handler

import (
	"net/http"
	"net/http/httptest"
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

func TestKunWorkspaceScopeRoutesAreServedUnderAPI(t *testing.T) {
	router := chi.NewRouter()
	(&Handler{}).KunMount(KunScopeWorkspace, router, KunRouteDeps{})
	for _, path := range []string{"/api/kun/log-export/config", "/api/kun/issue-actions/config"} {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d, want 200", path, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/kun/log-export/config", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unprefixed route should not exist, got %d", rec.Code)
	}
}
