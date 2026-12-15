package discovery

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Local-only. Neither credentials, readers, session bodies nor remote graphs
// belong here. Re-evaluate publication policy and source files on every start.
type checkpoint struct {
	RetentionSeconds int64            `json:",omitempty"`
	Starts           map[string]int64 `json:",omitempty"`
	Scope            string
	Events           []api.Observation
	Bindings         []Binding
	Pending          []pendingShell
}
type pendingShell struct {
	Trace, Span, Root string
	Start, End        int64
	Expires           time.Time
	Dispatched        int64
}

func (b *Buffer) Recover(path string) error {
	c := b.cfg
	scope, err := json.Marshal([]any{1, c.Node, c.Topic, c.Auth, c.Server, c.Servers, c.CA, c.Cert, c.AutoPublish, c.Sessions})
	if err != nil {
		return err
	}
	b.path, b.scope = path, api.Digest(scope)
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > 64<<20 {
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
	if state.Scope != b.scope {
		log.Print("discovery configuration changed; ignoring previous state")
		return nil
	}
	if len(state.Starts) > api.MaxNodeSessions || len(state.Bindings)+len(c.Sessions) > api.MaxNodeSessions {
		return fmt.Errorf("too many discovery bindings in %s", path)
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
		if _, ok := c.AutoPublish[v.Harness]; !ok || seen[v.Session] || v.NativeID == "" || len(v.NativeID) > 256 || v.Session != c.Node+"/otel-"+api.Digest([]byte(v.Harness + "\x00" + v.NativeID))[:32] {
			return fmt.Errorf("invalid discovery binding in %s", path)
		}
		seen[v.Session] = true
	}
	for id, at := range state.Starts {
		if !api.ValidID(id) || at <= 0 || at > 253402300799 {
			return fmt.Errorf("invalid session start in %s", path)
		}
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
	if state.RetentionSeconds < 0 || state.RetentionSeconds > 31536000 {
		return fmt.Errorf("invalid retention policy in %s", path)
	}
	b.policy = state.RetentionSeconds
	b.starts = state.Starts
	b.events, b.bindings, b.shell = state.Events, state.Bindings, w
	b.dirty, b.shell.changed = true, true
	b.Recovered = len(b.events)+len(b.shell.order) > 0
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
	state := checkpoint{RetentionSeconds: b.policy, Starts: b.starts, Scope: b.scope, Events: b.events, Bindings: b.bindings}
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
	if err = os.Rename(f.Name(), b.path); err != nil {
		return err
	}
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer d.Close()
	if err = d.Sync(); err != nil {
		return err
	}
	b.unsaved = false
	return nil
}
