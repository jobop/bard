package daemon

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestConfirmationRequiresReadBackAndStableSource(t *testing.T) {
	for _, test := range []struct{ scenario, want string }{
		{"changed", "session changed"},
		{"missing", "archive read-back failed"},
		{"wrong-tag", "archive read-back failed"},
		{"wrong-revision", "invalid or expired store receipt"},
		{"expired-receipt", "invalid or expired store receipt"},
		{"bad-version", "invalid or expired store receipt"},
		{"ok", ""},
	} {
		t.Run(test.scenario, func(t *testing.T) {
			path := t.TempDir() + "/session"
			write := func(text string) {
				if err := os.WriteFile(path, []byte(text), 0600); err != nil {
					t.Error(err)
				}
			}
			write(`{"type":"session","id":"x"}`)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/topology/related", "/topology/lookup":
					api.Reply(w, api.Graph{Version: "1", MaxSessionUploadBytes: 1024, SessionTTLSeconds: 60, CallTTLSeconds: 60})
				case "/publish", "/archive-check":
					if test.want == "invalid or expired store receipt" {
						t.Error("invalid receipt reached directory")
					}
					api.Reply(w, true)
				case api.Files + "a/x":
					if r.Method == http.MethodPut {
						var m api.Meta
						if err := json.Unmarshal([]byte(r.Header.Get("Bard-Meta")), &m); err != nil {
							t.Error(err)
						}
						receipt := m.StoreReceipt()
						switch test.scenario {
						case "wrong-revision":
							receipt.Revision++
						case "expired-receipt":
							receipt.ExpiresAt = 1
						case "bad-version":
							receipt.Version = api.Digest(nil)
						}
						api.Reply(w, receipt)
						return
					}
					tag := r.Header.Get("If-None-Match")
					switch test.scenario {
					case "changed":
						write(`{"type":"session","id":"y"}`)
					case "missing":
						w.WriteHeader(404)
						return
					case "wrong-tag":
						tag = "wrong"
					}
					w.Header().Set("ETag", tag)
					w.WriteHeader(304)
				default:
					t.Errorf("unexpected request %s", r.URL.Path)
					w.WriteHeader(400)
				}
			}))
			defer srv.Close()
			addr := strings.TrimPrefix(srv.URL, "http://")
			d, err := New(api.Config{Auth: api.Auth{Mode: "none"}, Node: "a", Namespace: "demo", Server: addr, StoreAddress: addr, Sessions: map[string]api.Spec{"x": {Harness: "pi", Path: path, Native: true}}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := d.finalize(context.Background(), api.Query{Session: "a/x", SnapshotOnly: true})
			if test.want == "" {
				if err != nil || !res.Confirmed || !res.SnapshotOnly {
					t.Fatal(res, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), test.want) || res.Confirmed {
				t.Fatal(res, err)
			}
		})
	}
}
