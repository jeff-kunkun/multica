package handler

// Kun patch registry (patch 00-kunpatch-base).
//
// Local patches on top of official Multica add their HTTP routes through this
// registry instead of editing cmd/server/router.go. Each patch ships its own
// file(s) in this package (prefix kun_) and registers its routes from init():
//
//	func init() {
//		KunRegisterRoutes(KunScopePublic, func(r chi.Router, h *Handler, d KunRouteDeps) {
//			r.With(d.AuthRL).Post("/auth/login", h.KunPasswordLogin)
//		})
//	}
//
// The official router calls h.KunMount(scope, r, deps) once per scope, so a new
// official release only needs those few hook lines re-applied.

import (
	"net/http"
	"sort"
	"sync"

	"github.com/go-chi/chi/v5"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

// KunRouteScope names a place in the official router where patches may mount.
type KunRouteScope string

const (
	// KunScopePublic: no authentication (next to /auth/send-code).
	KunScopePublic KunRouteScope = "public"
	// KunScopeDaemon: inside /api/daemon (daemon-authenticated). Paths are relative to /api/daemon.
	KunScopeDaemon KunRouteScope = "daemon"
	// KunScopeUser: authenticated, no workspace context (next to /api/me).
	KunScopeUser KunRouteScope = "user"
	// KunScopeWorkspaceAdminByURL: inside /api/workspaces/{id}, owner/admin only. Paths are relative.
	KunScopeWorkspaceAdminByURL KunRouteScope = "workspace-admin-by-url"
	// KunScopeWorkspace: authenticated + workspace member (X-Workspace-* header).
	KunScopeWorkspace KunRouteScope = "workspace"
)

// KunRouteDeps carries router-local values patches may need.
type KunRouteDeps struct {
	AuthRL       func(http.Handler) http.Handler
	AuthVerifyRL func(http.Handler) http.Handler
	Queries      *db.Queries
}

type kunRouteEntry struct {
	order int
	fn    func(r chi.Router, h *Handler, d KunRouteDeps)
}

var (
	kunRoutesMu sync.Mutex
	kunRoutes   = map[KunRouteScope][]kunRouteEntry{}
	kunSeq      int
)

// KunRegisterRoutes registers route-mounting code for a scope. Call from init().
func KunRegisterRoutes(scope KunRouteScope, fn func(r chi.Router, h *Handler, d KunRouteDeps)) {
	kunRoutesMu.Lock()
	defer kunRoutesMu.Unlock()
	kunSeq++
	kunRoutes[scope] = append(kunRoutes[scope], kunRouteEntry{order: kunSeq, fn: fn})
}

// KunMount mounts every patch route registered for scope. Called by the router.
func (h *Handler) KunMount(scope KunRouteScope, r chi.Router, d KunRouteDeps) {
	kunRoutesMu.Lock()
	entries := append([]kunRouteEntry(nil), kunRoutes[scope]...)
	kunRoutesMu.Unlock()
	sort.Slice(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
	for _, e := range entries {
		e.fn(r, h, d)
	}
}

// KunRegisteredScopes reports how many mount functions each scope has (tests/diagnostics).
func KunRegisteredScopes() map[KunRouteScope]int {
	kunRoutesMu.Lock()
	defer kunRoutesMu.Unlock()
	out := make(map[KunRouteScope]int, len(kunRoutes))
	for k, v := range kunRoutes {
		out[k] = len(v)
	}
	return out
}
