package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/jobop/bard/internal/api"
)

// All viewers share one join per namespace revision. Keep immutable registration
// references and only materialize metadata touched by a span or an archive.
// Neither this index nor its unredacted addresses may leave the registry.
type routingIndex struct {
	ready                  chan struct{}
	base                   string
	next                   int64
	live                   map[string]api.Registration
	joined                 api.Graph
	owned, calls, incoming map[string][]string
	roots                  map[string]map[string]bool
	orphans                map[string][]api.Observation
	versions               sync.Map // registered node -> digest of the authorized projection
}

// Reader hints affect discovery only. The Store checks credentials on each request.
func sessionView(n, id string, m api.Meta) api.Meta {
	if len(m.Readers) > 0 && n != sessionOwner(id) && !slices.Contains(m.Readers, n) {
		m.Readable = false
	}
	m.Readers = nil
	if !m.Readable {
		m.Address = ""
		m.Description = ""
		m.Metadata = nil
	}
	return m
}

func sessionOwner(id string) string {
	n, _, _ := strings.Cut(id, "/")
	return n
}

func participants(c api.Invocation, visit func(string)) {
	if c.Caller != "" {
		visit(c.Caller)
	}
	visit(c.Callee)
	for _, id := range c.Prior {
		visit(id)
	}
	for _, id := range c.Sources {
		visit(id)
	}
}

func (x *routingIndex) liveMeta(id string) (api.Meta, bool) {
	row := x.live[sessionOwner(id)]
	m, ok := row.Sessions[id]
	m.Readable = true
	if m.Retrieval == "" {
		m.Retrieval = "http"
	}
	return m, ok
}

func (s *Registry) buildRoutes(x *routingIndex, t string, now int64, live []liveInput, saved []archiveInput) {
	x.live = make(map[string]api.Registration)
	x.owned = map[string][]string{}
	x.calls = map[string][]string{}
	x.incoming = map[string][]string{}
	x.roots = map[string]map[string]bool{}
	x.orphans = map[string][]api.Observation{}
	g := api.Graph{Sessions: map[string]api.Meta{}}
	events, witnesses, _, nextOpen := liveEvents(live, now, s.cfg.CallTTLSeconds)
	for _, l := range live {
		if len(l.reg.Sessions) > 0 {
			x.live[l.owner] = l.reg
		}
	}
	// Match an archive to the exact live version before accepting its evidence.
	add := func(id string) {
		if _, exists := g.Sessions[id]; !exists {
			if m, ok := x.liveMeta(id); ok {
				g.Sessions[id] = m
			}
		}
	}
	for _, row := range saved {
		add(row.id)
	}
	fallback := s.archives(&g, "", t, &events, saved, now)
	known := map[string]bool{}
	for _, e := range events {
		add(e.Session)
		if e.Kind == "dispatch" {
			known[e.Trace+"/"+e.Span] = true
		}
		if e.Kind == "open" {
			owner := sessionOwner(e.Session)
			if x.roots[owner] == nil {
				x.roots[owner] = map[string]bool{}
			}
			x.roots[owner][e.Trace] = true
		}
	}
	for _, e := range events {
		if e.Kind == "open" && e.Parent != "" && !known[e.Trace+"/"+e.Parent] {
			x.orphans[e.Trace] = append(x.orphans[e.Trace], e)
		}
	}
	joinCalls(&g, append(events, witnesses...), s.cfg.CallTTLSeconds)
	x.joined, x.next = g.Active(now)
	if nextOpen > 0 && (x.next == 0 || nextOpen < x.next) {
		x.next = nextOpen
	}
	if fallback > 0 && (x.next == 0 || fallback < x.next) {
		x.next = fallback
	}
	// A purely local publication can expire without any observation or write.
	for _, row := range x.live {
		for _, m := range row.Sessions {
			if m.ExpiresAt > now && (x.next == 0 || m.ExpiresAt < x.next) {
				x.next = m.ExpiresAt
			}
		}
	}
	for id := range x.joined.Sessions {
		owner := sessionOwner(id)
		x.owned[owner] = append(x.owned[owner], id)
	}
	for key, c := range x.joined.Calls {
		x.incoming[c.Callee] = append(x.incoming[c.Callee], key)
		seen := map[string]bool{}
		participants(c, func(id string) {
			owner := sessionOwner(id)
			if !seen[owner] {
				x.calls[owner] = append(x.calls[owner], key)
				seen[owner] = true
			}
		})
	}
}

func (x *routingIndex) hints(n string) []string {
	var out []string
	for trace := range x.roots[n] {
		for _, e := range x.orphans[trace] {
			if sessionOwner(e.Session) != n {
				out = append(out, trace+"/"+e.Parent)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// A point lookup selects a session, optionally with its incoming activations.
// Normal subscriptions include local publications and all roles needed for
// dispatch confirmation, upstream selection and archive finalization.
func (x *routingIndex) selectView(n string, q api.Query, source api.Graph, meta func(string) (api.Meta, bool)) api.Graph {
	g := api.Graph{Sessions: map[string]api.Meta{}, Calls: map[string]api.Invocation{}}
	add := func(id string) {
		if m, ok := meta(id); ok {
			g.Sessions[id] = m
		}
	}
	keys := x.calls[n]
	if q.Invocation != "" {
		keys = []string{q.Invocation}
	} else if q.Session != "" {
		add(q.Session)
		keys = nil
		if q.Op == "topology" {
			keys = x.incoming[q.Session]
		}
	} else {
		for id := range x.live[n].Sessions {
			add(id)
		}
		for _, id := range x.owned[n] {
			add(id)
		}
		g.PendingParents = x.hints(n)
	}
	var roots []string
	for _, key := range keys {
		c, ok := source.Calls[key]
		if !ok {
			continue
		}
		involved := false
		participants(c, func(id string) {
			if sessionOwner(id) == n {
				involved = true
			}
		})
		if q.Session == "" && !involved {
			continue
		}
		g.Calls[key] = c
		participants(c, add)
		if q.Session == "" && sessionOwner(c.Callee) == n && !c.UpstreamDisabled && len(c.ParentCalls) > 0 {
			roots = append(roots, key)
		}
	}
	// Expand only local consumers. An ancestor's other activations, children
	// and unrelated sessions on the same node do not enter this subscription.
	if len(roots) > 0 {
		source.WalkUpstream(roots, nil, func(key string, c api.Invocation, _ int) {
			if _, present := g.Calls[key]; !present {
				g.Calls[key] = c
				participants(c, add)
			}
		})
	}
	return g
}

func (s *Registry) projectRoutes(x *routingIndex, n, t string, q api.Query, now int64) (api.Graph, error) {
	meta := func(id string) (api.Meta, bool) {
		m, ok := x.joined.Sessions[id]
		if !ok {
			m, ok = x.liveMeta(id)
		}
		if !ok || m.Expired(now) {
			return api.Meta{}, false
		}
		m = sessionView(n, id, m)
		return m, true
	}
	if len(s.cfg.TopologyFilters) == 0 {
		return x.selectView(n, q, x.joined, meta), nil
	}
	// A custom whole-graph filter must see the same authorized input as /topology.
	var g api.Graph
	if s.filters.RowLocal() {
		g = x.selectView(n, q, x.joined, meta)
	} else {
		g = api.Graph{Sessions: map[string]api.Meta{}, Calls: maps.Clone(x.joined.Calls)}
		add := func(id string) {
			if m, ok := meta(id); ok {
				g.Sessions[id] = m
			}
		}
		for _, l := range x.live {
			for id := range l.Sessions {
				add(id)
			}
		}
		for id := range x.joined.Sessions {
			add(id)
		}
	}
	filtered, err := s.filters.Apply(n, t, g)
	if err != nil {
		return api.Graph{}, err
	}
	return x.selectView(n, q, filtered, func(id string) (api.Meta, bool) { m, ok := filtered.Sessions[id]; return m, ok }), nil
}

// Hash only the visible records. A revision elsewhere in the namespace must
// not initiate a manifest exchange, even after switching registry replicas.
func projectionVersion(n, t string, g api.Graph) (string, error) {
	h := sha256.New()
	enc := json.NewEncoder(h)
	if err := enc.Encode([]any{n, t, g.PendingParents}); err != nil {
		return "", err
	}
	for _, id := range slices.Sorted(maps.Keys(g.Sessions)) {
		if err := enc.Encode([]any{"s", id, g.Sessions[id]}); err != nil {
			return "", err
		}
	}
	for _, id := range slices.Sorted(maps.Keys(g.Calls)) {
		if err := enc.Encode([]any{"c", id, g.Calls[id]}); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func (s *Registry) subscription(w http.ResponseWriter, r *http.Request, n, t string) {
	var q api.Query
	var sdkHarness string
	var manifest *api.Manifest
	var inventory api.Inventory
	indexed := r.Header.Get("Accept") == api.DirectoryMedia
	since := r.URL.Query().Get("since")
	switch {
	case r.URL.Path == "/sdk/upstream":
		var in struct {
			Invocation string
			Session    string
			Harness    string
			Baggage    string
		}
		if !api.Decode(w, r, &in) {
			return
		}
		if !api.ValidCall(in.Invocation) || !api.ValidID(in.Session) || sessionOwner(in.Session) != n || in.Harness == "" {
			http.Error(w, "invalid activation", 400)
			return
		}
		if api.BaggageDisablesReads(in.Baggage) || !s.cfg.LoadsUpstream() {
			api.Reply(w, api.Graph{UpstreamStatus: "disabled"})
			return
		}
		q.Invocation = in.Invocation
		q.Current = in.Session
		sdkHarness = in.Harness
		since = ""
	case r.URL.Path == "/topology/lookup":
		if !api.Decode(w, r, &q) {
			return
		}
		if q.Invocation != "" || !api.ValidID(q.Session) || (q.Op != "topology" && q.Op != "fetch") {
			http.Error(w, "invalid lookup", 400)
			return
		}
		indexed = false
		since = ""
	case indexed:
		if !api.Decode(w, r, &manifest) {
			return
		}
	case r.Header.Get("Accept") == api.PageMedia:
		if !api.Decode(w, r, &inventory) {
			return
		}
	}
	var x *routingIndex
	var now time.Time
	var degraded bool
acquire:
	for {
		s.mu.Lock()
		now = time.Now()
		s.expireLeases(now)
		degraded = s.shared != nil && !s.shared.synced()
		base := s.directoryVersion(t)
		x = s.routes[t]
		if x != nil && x.base == base {
			select {
			case <-x.ready:
				if x.next == 0 || now.Unix() < x.next {
					s.mu.Unlock()
					break acquire
				}
			default:
				s.mu.Unlock()
				select {
				case <-x.ready:
					continue
				case <-r.Context().Done():
					return
				}
			}
		}
		x = &routingIndex{ready: make(chan struct{}), base: base}
		if s.routes == nil {
			s.routes = map[string]*routingIndex{}
		}
		s.routes[t] = x
		live, saved := s.liveRows(t), s.archiveRows(t)
		s.mu.Unlock()
		s.buildRoutes(x, t, now.Unix(), live, saved)
		close(x.ready)
		break
	}
	if since != "" {
		if v, ok := x.versions.Load(n); ok && v == since {
			api.Reply(w, s.unchanged(since, degraded))
			return
		}
	}
	g, err := s.projectRoutes(x, n, t, q, now.Unix())
	if err != nil {
		http.Error(w, "topology filter failed", 500)
		return
	}
	g.Version, err = projectionVersion(n, t, g)
	if err != nil {
		http.Error(w, "invalid directory", 500)
		return
	}
	if sdkHarness != "" {
		if g.Sessions[q.Current].Harness != sdkHarness {
			http.Error(w, "unknown activation", 404)
			return
		}
		view, err := api.SelectUpstream(g, q, n, nil)
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		view.Degraded = degraded
		view.MaxSessionUploadBytes = s.uploadLimit
		// A stale discovery hint must not outlive any witness in this projection.
		_, until := g.Active(now.Unix())
		api.Reply(w, struct {
			api.Graph
			CacheUntil int64 `json:"cache_until"`
		}{view.WithStatus(), until})
		return
	}
	if q.Session == "" {
		x.versions.Store(n, g.Version)
	}
	if g.Version == since {
		api.Reply(w, s.unchanged(since, degraded))
		return
	}
	g.Degraded = degraded
	g.SessionTTLSeconds = s.cfg.SessionTTLSeconds
	g.CallTTLSeconds = s.cfg.CallTTLSeconds
	g.MaxSessionUploadBytes = s.uploadLimit
	if indexed {
		if since != "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
		w.Header().Set("Content-Type", api.DirectoryMedia)
		_ = http.NewResponseController(w).Flush()
		if api.WriteDirectory(w, g, manifest) != nil {
			panic(http.ErrAbortHandler)
		}
		return
	}
	body, err := json.Marshal(g)
	if err != nil {
		http.Error(w, "invalid directory", 500)
		return
	}
	inventory.Reply(w, body)
}
