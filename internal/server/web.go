package server

import (
	_ "embed"
	"net/http"
	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/identity"
)

//go:embed web/index.html
var index []byte

//go:embed web/app.js
var javascript []byte

// WithWeb is installed only by an explicitly enabled standalone Server.
// The browser cannot select another certificate identity, invoke an admin
// action or read snapshots through these routes.
func (s *Registry) WithWeb() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/web" && !strings.HasPrefix(r.URL.Path, "/web/") {
			s.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Method != "GET" {
			http.Error(w, "read only", 405)
			return
		}
		n, t := identity.PeerFor(s.cfg.Auth, r)
		if s.cfg.Auth.None() {
			t = s.cfg.Namespace
			if t == "" {
				t = api.DefaultNamespace
			}
			n = r.URL.Query().Get("node")
			if n == "" {
				n = "web"
			}
		}
		if !s.accepts(n, t) {
			http.Error(w, "denied", 403)
			return
		}
		switch r.URL.Path {
		case "/web":
			http.Redirect(w, r, "/web/", http.StatusTemporaryRedirect)
		case "/web/":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write(index)
		case "/web/app.js":
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			w.Write(javascript)
		case "/web/data":
			if s.shared != nil && !s.shared.ready() {
				http.Error(w, "registry not synchronized", 503)
				return
			}
			s.topology(w, r, n, t, true)
		default:
			http.NotFound(w, r)
		}
	})
}

type webSession struct {
	Harness   string `json:"harness"`
	Access    bool   `json:"readable"`
	Location  string `json:"location"`
	Recovered bool   `json:"recovered,omitempty"`
}

// Only project the fields needed to render the already-filtered graph.
func (s *Registry) webView(w http.ResponseWriter, g api.Graph, n, t string) {
	sessions := map[string]webSession{}
	recovered := map[string]bool{}
	s.mu.Lock()
	for _, row := range s.liveRows(t) {
		if row.reg.Recovered {
			recovered[sessionOwner(row.owner)] = true
		}
	}
	for id, m := range g.Sessions {
		owner, _, _ := strings.Cut(id, "/")
		sessions[id] = webSession{m.Harness, m.Readable, m.Retrieval, recovered[owner]}
	}
	s.mu.Unlock()
	api.Reply(w, map[string]any{"degraded": g.Degraded, "namespace": t, "node": n, "sessions": sessions, "calls": g.Calls, "now": time.Now().Unix(), "version": g.Version})
}
