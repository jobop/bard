package discovery

import (
	"encoding/json"
	"maps"
	"slices"

	"github.com/jobop/bard/internal/api"
)

// Static keys are node/alias, automatic keys are harness names. Readers,
// descriptive metadata and output format are evaluated by the live library.
func sourceIDs(c api.Config) map[string]string {
	ids := make(map[string]string, len(c.Sessions)+len(c.AutoPublish))
	for alias, spec := range c.Sessions {
		raw, _ := json.Marshal([3]string{spec.Harness, spec.NativeID, spec.Path})
		ids[c.Node+"/"+alias] = api.Digest(raw)
	}
	for h, src := range c.AutoPublish {
		raw := []byte(src.Path)
		if src.JSONL != nil {
			raw, _ = json.Marshal([]any{src.Path, src.JSONL})
		}
		ids[h] = api.Digest(raw)
	}
	return ids
}

// Version 1 stored one digest of the entire configuration. Starts can
// reconstruct the previous static map after an addition. Only accept it
// when the original digest matches, never infer trust from the aliases.
func (s *checkpoint) upgrade(c api.Config) bool {
	matches := func(sessions map[string]api.Spec) bool {
		raw, err := json.Marshal([]any{1, c.Node, c.Namespace, api.RegistryScope(), c.Server, c.Servers, "", "", c.AutoPublish, sessions})
		return err == nil && api.Digest(raw) == s.Scope
	}
	if !matches(c.Sessions) {
		old := make(map[string]api.Spec)
		for alias, spec := range c.Sessions {
			if _, ok := s.Starts[c.Node+"/"+alias]; ok {
				old[alias] = spec
			}
		}
		switch {
		case matches(old):
			c.Sessions = old
		case matches(nil):
			c.Sessions = nil
		case matches(map[string]api.Spec{}):
			c.Sessions = map[string]api.Spec{}
		default:
			return false
		}
	}
	s.Sources = sourceIDs(c)
	return true
}

// Drop a changed source's own observations, never the whole trace. Other
// participants may have independent branches in the same trace.
func (s *checkpoint) reconcile(c api.Config, current map[string]string) {
	drop := map[string]bool{}
	for id, fingerprint := range s.Sources {
		if current[id] != fingerprint {
			drop[id] = true
		}
	}
	for alias, spec := range c.Sessions {
		id := c.Node + "/" + alias
		if s.Sources[id] == "" {
			// A newly configured alias might shadow an automatic session.
			drop[id] = true
		}
		if spec.NativeID != "" {
			auto := c.Node + "/otel-" + api.Digest([]byte(spec.Harness + "\x00" + spec.NativeID))[:32]
			if _, static := s.Sources[auto]; !static {
				drop[auto] = true
			}
		}
	}
	changed := func(id, h string) bool {
		return drop[id] || (s.Sources[id] == "" && drop[h])
	}
	s.Bindings = slices.DeleteFunc(s.Bindings, func(v Binding) bool {
		if changed(v.Session, v.Harness) {
			delete(s.Starts, v.Session)
			return true
		}
		return false
	})
	// Match the live window's oldest-first eviction when static slots grow.
	if n := len(s.Bindings) + len(c.Sessions) - api.MaxNodeSessions; n > 0 {
		for _, v := range s.Bindings[:n] {
			delete(s.Starts, v.Session)
		}
		s.Bindings = s.Bindings[n:]
	}
	maps.DeleteFunc(s.Starts, func(id string, _ int64) bool { return drop[id] })
	removedRoots := map[string]bool{}
	s.Events = slices.DeleteFunc(s.Events, func(e api.Observation) bool {
		if !changed(e.Session, e.Harness) {
			return false
		}
		if e.Kind == "open" {
			removedRoots[e.Trace+"/"+e.Span] = true
		}
		return true
	})
	s.Pending = slices.DeleteFunc(s.Pending, func(p pendingShell) bool { return removedRoots[p.Trace+"/"+p.Root] })
}
