package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/archive"
	"github.com/jobop/bard/internal/discovery"
	"github.com/jobop/bard/internal/server"
)

// The source mtime is a revision, but only the filtered bytes go to the Store.
func TestArchiveKeepsStoreRevision(t *testing.T) {
	start := func(t *testing.T, dir, srv, addr string) *Daemon {
		t.Helper()
		d, err := New(api.Config{Node: "app", Namespace: "team", Server: strings.TrimPrefix(srv, "http://"),
			Storage: api.Storage{Type: "http", Endpoint: addr}, Sessions: map[string]api.Spec{"thread": {Provider: "dsh", Path: dir + "/input"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.RecoverSources(dir + "/node"); err != nil {
			t.Fatal(err)
		}
		d.syncGraph()
		return d
	}
	const id = "app/thread"
	if dir := os.Getenv("BARD_ARCHIVE_CHILD_DIR"); dir != "" {
		d := start(t, dir, os.Getenv("BARD_ARCHIVE_CHILD_SERVER"), os.Getenv("BARD_ARCHIVE_CHILD_STORE"))
		_, err := d.upload(id)
		t.Fatal("child survived registration attempt", err)
	}
	for _, scenario := range []string{"evidence", "retry", "unchanged", "restart", "superseded", "registry-limit", "store-limit"} {
		t.Run(scenario, func(t *testing.T) {
			store, err := archive.Open(api.Storage{Type: "memory"})
			if err != nil {
				t.Fatal(err)
			}
			service := archive.Service{Namespace: "team", Store: store}
			var writes atomic.Int32
			files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPut {
					if writes.Add(1) == 2 && scenario == "store-limit" {
						w.Header().Set("Bard-Max-Bytes", "80")
						http.Error(w, "too large", 413)
						return
					}
				}
				service.ServeHTTP(w, r)
			}))
			defer files.Close()
			addr := strings.TrimPrefix(files.URL, "http://")
			reg, err := server.New(api.Config{Archives: map[string]string{"team": addr}, CallTTLSeconds: 10, SessionTTLSeconds: 60})
			if err != nil {
				t.Fatal(err)
			}
			defer reg.Close()
			var fail atomic.Bool
			child := make(chan *os.Process, 1)
			var last atomic.Pointer[api.Publication]
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/publish" {
					if fail.Swap(false) {
						if scenario == "restart" {
							// Kill after a confirmed PUT, while /publish is in flight.
							if err := (<-child).Kill(); err != nil {
								t.Error(err)
							}
						}
						http.Error(w, "registration unavailable", 503)
						return
					}
					var body bytes.Buffer
					r.Body = io.NopCloser(io.TeeReader(r.Body, &body))
					reg.ServeHTTP(w, r)
					var p api.Publication
					if err := json.Unmarshal(body.Bytes(), &p); err != nil {
						t.Error(err)
					}
					last.Store(&p)
					return
				}
				reg.ServeHTTP(w, r)
			}))
			defer proxy.Close()
			dir := t.TempDir()
			path := dir + "/input"
			d := start(t, dir, proxy.URL, addr)
			defer func() { d.Close() }()
			states := map[string]*archiveState{}
			raw := ""
			appendLine := func(at int64, line string) api.Meta {
				t.Helper()
				raw += line + "\n"
				if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
				stamp := time.Unix(at, 0)
				if err := os.Chtimes(path, stamp, stamp); err != nil {
					t.Fatal(err)
				}
				if scenario == "restart" && at == 200 {
					d.Close()
					cmd := exec.Command(os.Args[0], "-test.run=^TestArchiveKeepsStoreRevision$")
					cmd.Env = append(os.Environ(), "BARD_ARCHIVE_CHILD_DIR="+dir, "BARD_ARCHIVE_CHILD_SERVER="+proxy.URL, "BARD_ARCHIVE_CHILD_STORE="+addr)
					if err := cmd.Start(); err != nil {
						t.Fatal(err)
					}
					child <- cmd.Process
					if cmd.Wait() == nil || fail.Load() {
						t.Fatal("child did not reach the crash point")
					}
					d = start(t, dir, proxy.URL, addr)
					states = map[string]*archiveState{}
				} else {
					d.lib.setLeases(d.Discovery.Starts(time.Now().Unix(), 60), 60)
					d.lib.refresh()
					d.archivePass(states)
				}
				g, err := d.lookupRemote(id, false)
				if err != nil {
					t.Fatal(err)
				}
				return g.Sessions[id]
			}
			open, err := d.Discovery.Lifecycle(discovery.Lifecycle{Op: "open", Alias: "thread", Harness: "dsh"})
			if err != nil {
				t.Fatal(err)
			}
			first := appendLine(100, `{"type":"user/message","data":{"content":"first"}}`)
			if first.Revision != 100e6 {
				t.Fatal(first)
			}
			if scenario == "registry-limit" || scenario == "store-limit" {
				if scenario == "registry-limit" {
					d.graph.MaxSessionUploadBytes = first.Size
				}
				old := appendLine(200, `{"type":"user/message","data":{"content":"second"}}`)
				attempts := writes.Load()
				d.archivePass(states)
				if old.Version != first.Version || !states[id].retry.IsZero() || writes.Load() != attempts {
					t.Fatal("oversized update displaced the last snapshot or retried unchanged bytes")
				}
				if _, err := service.Read(context.Background(), "app", id, first.Version, false); err != nil {
					t.Fatal(err)
				}
				if scenario == "registry-limit" {
					d.graph.MaxSessionUploadBytes = 1 << 20
					d.archivePass(states)
					if last.Load().Meta.Revision != 200e6 {
						t.Fatal("larger budget did not unblock the same version")
					}
				}
			} else if scenario == "evidence" {
				deadline := time.Now().Unix() + 10
				d.graph.Calls = map[string]api.Invocation{"late": {Callee: "worker/task", Sources: []string{id}, ExpiresAt: deadline}}
				before := last.Load()
				if next := d.archivePass(states); next.Unix() != deadline || last.Load() == before || writes.Load() != 1 {
					t.Fatal("late call dependency was not republished or scheduled for expiry")
				}
				if _, err = d.Discovery.Lifecycle(discovery.Lifecycle{Op: "finish", Alias: "thread", Harness: "dsh", Headers: open.Headers}); err != nil {
					t.Fatal(err)
				}
				same := appendLine(200, `{"type":"tool/result","data":{"text":"private"}}`)
				if same.StoreReceipt() != first.StoreReceipt() || writes.Load() != 1 || len(last.Load().Evidence) != 2 {
					t.Fatalf("evidence update changed receipt or rewrote body: %+v -> %+v", first, same)
				}
				// An explicit upload can advance the Store beyond the loop's receipt.
				manual, err := d.upload(id)
				if err != nil || manual.Meta.Revision != 200e6 {
					t.Fatal("manual update", manual.Meta, err)
				}
				d.graph.Calls = nil
				d.archivePass(states)
				states[id].retry = time.Now().Add(-time.Second)
				d.archivePass(states)
				if !states[id].retry.IsZero() || states[id].receipt != manual.Meta.StoreReceipt() {
					t.Fatal("automatic retry kept a superseded receipt")
				}
			} else {
				fail.Store(true)
				old := appendLine(200, `{"type":"user/message","data":{"content":"second"}}`)
				if old.Revision != first.Revision || scenario != "restart" && states[id].retry.IsZero() {
					t.Fatal("registration failure was not observed")
				}
				switch scenario {
				case "unchanged":
					states[id].retry = time.Now().Add(-time.Second)
					d.archivePass(states)
					if !states[id].retry.IsZero() || last.Load().Meta.Revision != 200e6 || writes.Load() != 2 {
						t.Fatal("retry of accepted bytes should only register the receipt")
					}
				case "superseded":
					// Another writer has already advanced both heads.
					pending, _ := d.pending.Load(id)
					m := pending.(api.Meta)
					m.Revision = 250e6
					data := []byte("rival")
					m.Size, m.Version = len(data), api.Digest(data)
					if _, err = service.Save(context.Background(), "app", id, m, data); err != nil {
						t.Fatal(err)
					}
					var ok bool
					if err = d.registry("/publish", api.Publication{Session: id, Meta: m}, &ok); err != nil || !ok {
						t.Fatal("competing writer failed", err)
					}
				}
			}
			final := appendLine(300, `{"type":"user/message","data":{"content":"latest"}}`)
			if final.Revision != 300e6 || !states[id].retry.IsZero() {
				t.Fatalf("new body not registered: %+v", final)
			}
			data, err := service.Read(context.Background(), "app", id, final.Version, false)
			if err != nil || !bytes.Contains(data, []byte("latest")) {
				t.Fatalf("latest body unavailable: %s %v", data, err)
			}
		})
	}
}
