package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"

	"strings"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Registrations and archive records are replaced as units. Copy just their
// headers under mu, then join events and project permissions outside the lock.
type liveInput struct {
	openUntil int64
	owner     string
	reg       api.Registration
}

func (s *Registry) liveRows(namespace string) []liveInput {
	var rows []liveInput
	prefix := namespace + "/"
	for id, l := range s.nodes {
		if owner, ok := strings.CutPrefix(id, prefix); ok {
			row := liveInput{owner: sessionOwner(owner), reg: l.Registration}
			if len(l.Observations) == 1 && l.Observations[0].Kind == "open" && isEventKey(id) {
				until := l.Observations[0].RecordedAt + s.cfg.CallTTLSeconds
				if until < l.until.Unix() {
					row.openUntil = until
				}
			}
			rows = append(rows, row)
		}
	}
	return rows
}

// Keep expired opens out of session discovery and orphan hints. Only an
// exact dispatch from the same activation can still use an open as evidence.
func liveEvents(live []liveInput, now, ttl int64) (events, witnesses []api.Observation, expired, next int64) {
	type activation struct{ trace, span, session, harness string }
	var roots map[activation][]api.Observation
	for _, row := range live {
		if until := row.openUntil; until > 0 {
			if until <= now {
				expired = max(expired, until)
				if roots == nil {
					roots = map[activation][]api.Observation{}
				}
				for _, e := range row.reg.Observations {
					k := activation{e.Trace, e.Span, e.Session, e.Harness}
					roots[k] = append(roots[k], e)
				}
				continue
			}
			if next == 0 || until < next {
				next = until
			}
		}
		events = append(events, row.reg.Observations...)
	}
	if len(roots) == 0 {
		return
	}
	active := events[:0]
	used := map[activation]bool{}
	for _, e := range events {
		if e.Kind == "dispatch" {
			k := activation{e.Trace, e.Parent, e.Session, e.Harness}
			if opens := roots[k]; len(opens) != 0 {
				// A dispatch must have been issued while its caller was active.
				if e.RecordedAt <= now-ttl || e.RecordedAt >= opens[0].RecordedAt+ttl {
					continue
				}
				if !used[k] {
					witnesses = append(witnesses, opens...)
					used[k] = true
				}
			}
		}
		active = append(active, e)
	}
	return active, witnesses, expired, next
}

func (s *Registry) directoryVersion(t string) string {
	if s.shared != nil {
		return s.shared.version(t)
	}
	return fmt.Sprintf("%d-%d", epoch, s.revisions[t])
}

func (s *Registry) viewVersion(n, t string, window ageWindow) string {
	if len(s.cfg.TopologyFilters) > 0 {
		return s.filters.Version(n, t, window.version)
	}
	if window.private {
		return api.Digest([]byte(n + "/" + t + "/" + window.version))
	}
	return window.version
}

func (s *Registry) buildView(n, t, base string, degraded bool, now int64, live []liveInput, saved []archiveInput) (api.Graph, ageWindow, error) {
	count := 0
	for _, l := range live {
		count += len(l.reg.Sessions)
	}
	g := api.Graph{
		Degraded: degraded, SessionTTLSeconds: s.cfg.SessionTTLSeconds, CallTTLSeconds: s.cfg.CallTTLSeconds,
		MaxSessionUploadBytes: s.uploadLimit, Version: base,
		Sessions: make(map[string]api.Meta, count),
	}
	observations, witnesses, expired, nextOpen := liveEvents(live, now, s.cfg.CallTTLSeconds)
	if expired > 0 {
		g.Version = api.Digest([]byte(fmt.Sprintf("%s/open/%d", base, expired)))
	}
	for _, l := range live {
		for id, m := range l.reg.Sessions {
			m.Readable = true
			if m.Retrieval == "" {
				m.Retrieval = "http"
			}
			g.Sessions[id] = m
		}
	}
	fallback := s.archives(&g, n, t, &observations, saved, now)
	joinCalls(&g, append(observations, witnesses...), s.cfg.CallTTLSeconds)
	g, next := g.Active(now)
	if nextOpen > 0 && (next == 0 || nextOpen < next) {
		next = nextOpen
	}
	if fallback > 0 && (next == 0 || fallback < next) {
		next = fallback
	}
	hints, private := unmatchedParents(observations, n)
	for id, m := range g.Sessions {
		private = private || len(m.Readers) > 0
		g.Sessions[id] = sessionView(n, id, m)
	}
	window := ageWindow{base: base, version: g.Version, next: next, private: private || len(s.cfg.TopologyFilters) > 0}
	g.Version = s.viewVersion(n, t, window)
	g.PendingParents = hints
	view, err := s.filters.Apply(n, t, g)
	return view, window, err
}

func replyBytes(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *Registry) unchanged(version string, degraded bool) api.Graph {
	return api.Graph{Degraded: degraded, SessionTTLSeconds: s.cfg.SessionTTLSeconds, CallTTLSeconds: s.cfg.CallTTLSeconds, MaxSessionUploadBytes: s.uploadLimit, Version: version, Unchanged: true}
}

func (s *Registry) topology(w http.ResponseWriter, r *http.Request, n, t string, web bool) {
	indexed := !web && r.Header.Get("Accept") == api.DirectoryMedia
	var manifest *api.Manifest
	if indexed && !api.Decode(w, r, &manifest) {
		return
	}
	var inventory api.Inventory
	if !web && r.Header.Get("Accept") == api.PageMedia {
		if !api.Decode(w, r, &inventory) {
			return
		}
	}
	var since string
	if r.URL.RawQuery != "" {
		// The daemon sends a single unescaped version. Preserve the standard
		// query parser for encoded values, repeated fields and Web requests.
		if v, ok := strings.CutPrefix(r.URL.RawQuery, "since="); ok && !strings.ContainsAny(v, "%+&;") {
			since = v
		} else {
			since = r.URL.Query().Get("since")
		}
	}
	// Wait at most once. A large uncached reply or a busy writer must not
	// serialize all following reads behind a succession of cache misses.
	waited := false
	for {
		s.mu.Lock()
		if waited && s.shared != nil && !s.shared.ready() {
			s.mu.Unlock()
			http.Error(w, "registry not synchronized", 503)
			return
		}
		now := time.Now()
		s.expireLeases(now)
		degraded := s.shared != nil && !s.shared.synced()
		base := s.directoryVersion(t)
		window := s.ages[t]
		key := viewKey{namespace: t, degraded: degraded}
		if window.private || len(s.cfg.TopologyFilters) > 0 {
			key.viewer = n
		}
		if window.valid(base, now.Unix()) {
			if !web && !indexed {
				if hit := s.responses.get(key, window.version); hit != nil {
					s.mu.Unlock()
					if hit.version == since {
						replyBytes(w, hit.probe)
					} else {
						inventory.Reply(w, hit.body)
					}
					return
				}
			}
			if since != "" && since == s.viewVersion(n, t, window) {
				s.mu.Unlock()
				if web {
					api.Reply(w, map[string]any{"degraded": degraded, "unchanged": true, "now": now.Unix()})
				} else {
					api.Reply(w, s.unchanged(since, degraded))
				}
				return
			}
		}
		if indexed {
			if since != "" {
				s.mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
				return
			}
			live, saved := s.liveRows(t), s.archiveRows(t)
			s.mu.Unlock()
			// A large initial transfer can span several lease intervals.
			_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(5 * time.Minute))
			view, age, err := s.buildView(n, t, base, degraded, now.Unix(), live, saved)
			if err != nil {
				http.Error(w, "topology filter failed", 500)
				return
			}
			s.mu.Lock()
			if age.valid(s.directoryVersion(t), time.Now().Unix()) {
				s.ages[t] = age
			}
			s.mu.Unlock()
			w.Header().Set("Content-Type", api.DirectoryMedia)
			_ = http.NewResponseController(w).Flush()
			if err = api.WriteDirectory(w, view, manifest); err != nil {
				panic(http.ErrAbortHandler)
			}
			return
		}
		flight := viewBuild{key, base}
		leader := false
		if !web {
			var done <-chan struct{}
			done, leader = s.responses.begin(flight)
			if !leader && !waited {
				s.mu.Unlock()
				select {
				case <-done:
					waited = true
					continue
				case <-r.Context().Done():
					return
				}
			}
		}
		live, saved := s.liveRows(t), s.archiveRows(t)
		s.mu.Unlock()
		s.renderTopology(w, n, t, web, now.Unix(), live, saved, flight, leader, inventory)
		return
	}
}

func (s *Registry) renderTopology(w http.ResponseWriter, n, t string, web bool, now int64, live []liveInput, saved []archiveInput, flight viewBuild, leader bool, inventory api.Inventory) {
	view, window, err := s.buildView(n, t, flight.base, flight.degraded, now, live, saved)
	var buf, probe bytes.Buffer
	if !web && err == nil {
		err = json.NewEncoder(&buf).Encode(view)
		if err == nil {
			err = json.NewEncoder(&probe).Encode(s.unchanged(view.Version, flight.degraded))
		}
	}
	s.mu.Lock()
	// A slow filter must never replace a newer generation or extend a deadline.
	if err == nil && window.valid(s.directoryVersion(t), time.Now().Unix()) {
		s.ages[t] = window
		if !web {
			key := viewKey{namespace: t, degraded: flight.degraded}
			if window.private {
				key.viewer = n
			}
			s.responses.put(&cachedView{key: key, base: window.version, version: view.Version, body: buf.Bytes(), probe: probe.Bytes()})
		}
	}
	if leader {
		s.responses.finish(flight)
	}
	s.mu.Unlock()
	if err != nil {
		http.Error(w, "topology filter failed", http.StatusInternalServerError)
		return
	}
	if web {
		s.webView(w, view, n, t)
	} else {
		inventory.Reply(w, buf.Bytes())
	}
}
