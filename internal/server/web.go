package server

import (
	_ "embed"
	"net/http"
	"net/url"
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
	return webHandler(s, func(r *http.Request) (string, string, bool) {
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
		return n, t, s.accepts(n, t)
	}, func(w http.ResponseWriter, r *http.Request, n, t string) {
		if s.shared != nil && !s.shared.ready() {
			http.Error(w, "registry not synchronized", 503)
			return
		}
		s.topology(w, r, n, t, true)
	})
}

// RemoteWeb reads the normal filtered directory under a fixed identity.
// Browser input never selects the upstream, publisher or namespace.
func RemoteWeb(c api.Config, client *http.Client) http.Handler {
	return webHandler(http.NotFoundHandler(), func(r *http.Request) (string, string, bool) {
		n, t := identity.PeerFor(c.Auth, r)
		return c.Node, c.Namespace, c.Auth.None() || (n == c.Node && t == c.Namespace)
	}, func(w http.ResponseWriter, r *http.Request, n, t string) {
		endpoint := c.Auth.RegistryURL(c.Server) + "/topology"
		if since := r.URL.Query().Get("since"); since != "" {
			endpoint += "?since=" + url.QueryEscape(since)
		}
		var graph api.Graph
		if err := api.Call(client, endpoint, api.Query{Op: "topology"}, &graph); err != nil {
			http.Error(w, "registry unavailable", http.StatusBadGateway)
			return
		}
		if graph.Unchanged {
			api.Reply(w, map[string]any{"degraded": graph.Degraded, "unchanged": true, "now": time.Now().Unix()})
			return
		}
		replyWeb(w, graph, n, t, nil)
	})
}

func webHandler(fallback http.Handler, viewer func(*http.Request) (string, string, bool), data func(http.ResponseWriter, *http.Request, string, string)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/web" && !strings.HasPrefix(r.URL.Path, "/web/") {
			fallback.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'unsafe-inline'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		if r.Method != "GET" {
			http.Error(w, "read only", 405)
			return
		}
		n, t, allowed := viewer(r)
		if !allowed {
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
			data(w, r, n, t)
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
	recovered := map[string]bool{}
	s.mu.Lock()
	for _, row := range s.liveRows(t) {
		if row.reg.Recovered {
			recovered[sessionOwner(row.owner)] = true
		}
	}
	s.mu.Unlock()
	replyWeb(w, g, n, t, recovered)
}

func replyWeb(w http.ResponseWriter, g api.Graph, n, t string, recovered map[string]bool) {
	sessions := make(map[string]webSession, len(g.Sessions))
	for id, m := range g.Sessions {
		owner, _, _ := strings.Cut(id, "/")
		sessions[id] = webSession{m.Harness, m.Readable, m.Retrieval, recovered[owner]}
	}
	api.Reply(w, map[string]any{"degraded": g.Degraded, "namespace": t, "node": n, "sessions": sessions, "calls": g.Calls, "now": time.Now().Unix(), "version": g.Version})
}
