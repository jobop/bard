package daemon

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/jobop/bard/internal/api"
)

// Pin a WAL read snapshot while the matching header is protected. Release
// the daemon lock before walking rows or writing to a potentially slow CLI.
type directoryRead struct {
	tx  *sql.Tx
	now int64
	g   api.Graph
}

func (d *Daemon) directoryRead() (*directoryRead, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.indexed {
		return nil, nil
	}
	tx, err := d.index.db.Begin()
	if err != nil {
		return nil, err
	}
	v := &directoryRead{tx, time.Now().Unix(), d.graph}
	var last int64
	if err = tx.QueryRow("SELECT coalesce(max(expires),0) FROM records WHERE expires<=?", v.now).Scan(&last); err != nil {
		tx.Rollback()
		return nil, err
	}
	if last > 0 {
		v.g.Version = api.Digest([]byte(v.g.Version + "/" + strconv.FormatInt(last, 10)))
	}
	v.g.SyncedAt = d.fetched.UTC().Format(time.RFC3339)
	v.g.Stale = d.failed || time.Since(d.fetched) > 2*d.interval
	return v, nil
}

func (v *directoryRead) session(id string) (api.Meta, bool, error) {
	var m api.Meta
	var data []byte
	err := v.tx.QueryRow("SELECT data FROM records WHERE kind='s' AND id=? AND (expires=0 OR expires>?)", id, v.now).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return m, false, nil
	}
	if err != nil {
		return m, false, err
	}
	if err = json.Unmarshal(data, &m); err != nil {
		return m, false, err
	}
	return m, true, nil
}

func (d *Daemon) lookupSession(id string) (api.Meta, bool, error) {
	v, err := d.directoryRead()
	if err != nil {
		return api.Meta{}, false, err
	}
	if v == nil {
		d.mu.Lock()
		defer d.mu.Unlock()
		m, ok := d.graph.Sessions[id]
		return m, ok, nil
	}
	defer v.tx.Rollback()
	return v.session(id)
}

// Evaluate visibility at read time so a session removal also affects calls
// in otherwise unchanged buckets. Never union independent activations.
func (v *directoryRead) calls(where string, args []any, load bool, visit func(string, api.Invocation) error) error {
	rows, err := v.tx.Query("SELECT id,data FROM records WHERE kind='c' AND (expires=0 OR expires>?) AND "+where, append([]any{v.now}, args...)...)
	if err != nil {
		return err
	}
	defer rows.Close()
	visible := func(id string) bool {
		if id == "" || err != nil {
			return false
		}
		if load {
			if _, ok := v.g.Sessions[id]; ok {
				return true
			}
			var m api.Meta
			var ok bool
			m, ok, err = v.session(id)
			if ok {
				v.g.Sessions[id] = m
			}
			return ok
		}
		var ok bool
		err = v.tx.QueryRow("SELECT EXISTS(SELECT 1 FROM records WHERE kind='s' AND id=? AND (expires=0 OR expires>?))", id, v.now).Scan(&ok)
		return ok
	}
	filter := func(ids []string) []string {
		keep := ids[:0]
		for _, id := range ids {
			if visible(id) {
				keep = append(keep, id)
			}
		}
		return keep
	}
	for rows.Next() {
		var id string
		var data []byte
		var c api.Invocation
		if err = rows.Scan(&id, &data); err != nil {
			return err
		}
		if err = json.Unmarshal(data, &c); err != nil {
			return err
		}
		if !visible(c.Callee) {
			if err != nil {
				return err
			}
			continue
		}
		if !visible(c.Caller) {
			c.Caller = ""
		}
		c.Prior, c.Sources = filter(c.Prior), filter(c.Sources)
		if err != nil {
			return err
		}
		if err = visit(id, c); err != nil {
			return err
		}
	}
	return rows.Err()
}

func (d *Daemon) activation(q api.Query) (api.Graph, error) {
	v, err := d.directoryRead()
	if err != nil {
		return api.Graph{}, err
	}
	if v == nil {
		g, err := d.topology()
		if err != nil {
			return api.Graph{}, err
		}
		return upstream(g, q, d.lib.cfg.Node)
	}
	defer v.tx.Rollback()
	v.g.Sessions = map[string]api.Meta{}
	v.g.Calls = map[string]api.Invocation{}
	where, key := "id=?", q.Invocation
	if key == "" {
		where, key = "callee=? LIMIT 2", q.Current
		m, ok, e := v.session(key)
		if e != nil {
			return api.Graph{}, e
		}
		if ok {
			v.g.Sessions[key] = m
		}
	}
	store := func(id string, c api.Invocation) error { v.g.Calls[id] = c; return nil }
	if err := v.calls(where, []any{key}, true, store); err != nil {
		return api.Graph{}, err
	}
	return api.SelectUpstream(v.g, q, d.lib.cfg.Node, func(parent string) error {
		return v.calls("id=?", []any{parent}, true, store)
	})
}

func (d *Daemon) localCalls() (api.Graph, error) {
	v, err := d.directoryRead()
	if err != nil {
		return api.Graph{}, err
	}
	if v == nil {
		return d.topology()
	}
	defer v.tx.Rollback()
	v.g.Calls = map[string]api.Invocation{}
	err = v.calls("local=1", nil, false, func(id string, c api.Invocation) error { v.g.Calls[id] = c; return nil })
	return v.g, err
}

// Explicit full exports are streamed too. Keep the CLI's existing JSON shape.
func (d *Daemon) serveIndex(w http.ResponseWriter, q api.Query) bool {
	v, err := d.directoryRead()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return true
	}
	if v == nil {
		return false
	}
	defer v.tx.Rollback()
	if q.Since == v.g.Version {
		v.g.Unchanged = true
		api.Reply(w, v.g)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	if err = v.export(w); err != nil {
		panic(http.ErrAbortHandler)
	}
	return true
}

func (v *directoryRead) export(dst io.Writer) error {
	w := bufio.NewWriterSize(dst, 64<<10)
	header, err := json.Marshal(v.g)
	if err != nil {
		return err
	}
	if _, err = w.Write(header[:len(header)-1]); err != nil {
		return err
	}
	field := ""
	add := func(name, id string, raw []byte) error {
		if field != name {
			if field != "" {
				w.WriteByte('}')
			}
			fmt.Fprintf(w, ",%q:{", name)
			field = name
		} else {
			w.WriteByte(',')
		}
		key, _ := json.Marshal(id)
		w.Write(key)
		w.WriteByte(':')
		_, err := w.Write(raw)
		return err
	}
	rows, err := v.tx.Query("SELECT id,data FROM records WHERE kind='s' AND (expires=0 OR expires>?)", v.now)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var data []byte
		if err = rows.Scan(&id, &data); err != nil {
			return err
		}
		if err = add("sessions", id, data); err != nil {
			return err
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	err = v.calls("1", nil, false, func(id string, c api.Invocation) error {
		b, e := json.Marshal(c)
		if e != nil {
			return e
		}
		return add("calls", id, b)
	})
	if err != nil {
		return err
	}
	if field != "" {
		w.WriteByte('}')
	}
	w.WriteString("}\n")
	return w.Flush()
}
