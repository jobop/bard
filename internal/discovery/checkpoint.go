package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/localfs"
)

// Local-only. Neither credentials, readers, session bodies nor remote graphs
// belong here. Re-evaluate publication policy and source files on every start.
type checkpoint struct {
	SessionTTLSeconds int64            `json:",omitempty"`
	Starts            map[string]int64 `json:",omitempty"`
	Scope             string
	Sources           map[string]string
	Events            []api.Observation
	Bindings          []Binding
	Pending           []pendingShell
}
type pendingShell struct {
	Trace, Span, Root string
	Start, End        int64
	Expires           time.Time
	Dispatched        int64
}

func (b *Buffer) Recover(path string) error {
	c := b.cfg
	// Preserve the v2 scope digest for existing anonymous discovery checkpoints.
	scope, err := json.Marshal([]any{2, c.Node, c.Namespace, api.RegistryScope(), c.Server, c.Servers, "", ""})
	if err != nil {
		return err
	}
	b.path, b.scope = path, api.Digest(scope)
	b.sources = sourceIDs(c)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || !localfs.Private(path, st) || st.Size() > 64<<20 {
		return fmt.Errorf("invalid discovery state file %s", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var state checkpoint
	if json.Unmarshal(raw, &state) != nil || !api.Version.MatchString(state.Scope) || len(state.Events) > api.MaxObservations || len(state.Pending) > maxShell || len(state.Bindings) > api.MaxNodeSessions {
		return fmt.Errorf("invalid discovery state in %s", path)
	}
	if state.Scope != b.scope && (state.Sources != nil || !state.upgrade(c)) {
		log.Print("discovery configuration changed; ignoring previous state")
		return nil
	}
	if len(state.Starts) > api.MaxNodeSessions || len(c.Sessions) > api.MaxNodeSessions {
		return fmt.Errorf("too many discovery bindings in %s", path)
	}
	if state.Sources == nil {
		return fmt.Errorf("missing discovery sources in %s", path)
	}
	staticCount := 0
	for key, digest := range state.Sources {
		if api.ValidID(key) {
			staticCount++
		}
		if (!api.ValidID(key) && !api.Name.MatchString(key)) || !api.Version.MatchString(digest) {
			return fmt.Errorf("invalid discovery source in %s", path)
		}
	}
	if staticCount+len(state.Bindings) > api.MaxNodeSessions {
		return fmt.Errorf("too many saved discovery bindings in %s", path)
	}
	seen := make(map[string]bool)
	for _, e := range state.Events {
		key := e.Trace + "/" + e.Span
		if seen[key] || !e.Valid(c.Node) || e.RecordedAt <= 0 {
			return fmt.Errorf("invalid discovery event in %s", path)
		}
		seen[key] = true
	}
	clear(seen)
	for _, v := range state.Bindings {
		if state.Sources[v.Harness] == "" || seen[v.Session] || v.NativeID == "" || len(v.NativeID) > 256 || v.Session != c.Node+"/otel-"+api.Digest([]byte(v.Harness + "\x00" + v.NativeID))[:32] {
			return fmt.Errorf("invalid discovery binding in %s", path)
		}
		seen[v.Session] = true
	}
	for id, at := range state.Starts {
		if !api.ValidID(id) || at <= 0 || at > 253402300799 {
			return fmt.Errorf("invalid session start in %s", path)
		}
	}
	rewrite := state.Scope != b.scope
	if !maps.Equal(state.Sources, b.sources) {
		state.reconcile(c, b.sources)
		rewrite = true
	}
	w := shellWindow{items: map[string]candidate{}}
	now := time.Now()
	for _, v := range state.Pending {
		if !v.Expires.After(now) {
			continue
		}
		if v.Root == v.Span || !api.ValidCall(v.Trace+"/"+v.Span) || !api.ValidCall(v.Trace+"/"+v.Root) || v.Start < 1 || v.End != 0 && v.End <= v.Start {
			return fmt.Errorf("invalid pending shell in %s", path)
		}
		key := v.Trace + "/" + v.Span
		if v.Dispatched == 0 {
			v.Dispatched = v.Expires.Add(-10 * time.Minute).Unix()
		}
		if _, exists := w.items[key]; exists || v.Dispatched < 1 || v.Dispatched > 253402300799 || v.Start > 1<<53-1 || v.End > 1<<53-1 {
			return fmt.Errorf("invalid pending shell in %s", path)
		}
		w.items[key] = candidate{v.Trace, v.Span, v.Root, v.Start, v.End, v.Expires, v.Dispatched}
		w.order = append(w.order, key)
	}
	if state.SessionTTLSeconds < 0 || state.SessionTTLSeconds > 31536000 {
		return fmt.Errorf("invalid retention policy in %s", path)
	}
	b.policy = state.SessionTTLSeconds
	b.starts = state.Starts
	b.events, b.bindings, b.shell = state.Events, state.Bindings, w
	b.dirty, b.shell.changed = true, true
	b.Recovered = len(b.events)+len(b.shell.order) > 0
	if rewrite {
		b.unsaved = true
		if err := b.Flush(); err != nil {
			return err
		}
	}
	log.Printf("recovered %d discovery observations and %d pending shells", len(b.events), len(b.shell.order))
	return nil
}

// Acknowledge OTLP batches only after the bounded observation window is durable.
// The directory lock is held by the daemon, and the buffer serializes batches.
func (b *Buffer) Flush() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.path == "" || !b.unsaved {
		return nil
	}
	state := checkpoint{SessionTTLSeconds: b.policy, Starts: b.starts, Scope: b.scope, Sources: b.sources, Events: b.events, Bindings: b.bindings}
	for _, k := range b.shell.order {
		c := b.shell.items[k]
		state.Pending = append(state.Pending, pendingShell{c.trace, c.span, c.root, c.start, c.end, c.expires, c.dispatched})
	}
	dir := filepath.Dir(b.path)
	f, err := os.CreateTemp(dir, ".bard-state-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(state)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if err = localfs.Commit(f.Name(), b.path); err != nil {
		return err
	}
	b.unsaved = false
	return nil
}
