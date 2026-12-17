package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestNamespaceSDKRecovery(t *testing.T) {
	const trace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	now := time.Now().Unix()
	root := api.Observation{Trace: trace, Span: "1111111111111111", Kind: "open", Session: "app/work", Harness: "x-orders", RecordedAt: now - 2}
	job := root
	job.Kind, job.Parent, job.Span, job.Sequence = "dispatch", root.Span, "2222222222222222", 1
	receipt := job
	receipt.Kind, receipt.Parent, receipt.Span, receipt.Sequence = "receive", job.Span, "3333333333333333", 2
	finish := root
	finish.Kind, finish.Parent, finish.Span = "finish", root.Span, "4444444444444444"
	other := root
	other.Span = "5555555555555555"
	otherJob := job
	otherJob.Span, otherJob.Parent = "6666666666666666", other.Span
	trace2 := root
	trace2.Trace = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	s, err := New(api.Config{Auth: api.Auth{Mode: "none"}, Archives: map[string]string{"prod": "store"}, CallTTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	// No worker, live leases or local checkpoint are present here.
	archivedRows := related(root.Session, []api.Observation{root, job, receipt, finish, other, otherJob, trace2})
	s.saved = map[string]archived{}
	s.saved["prod/app/work"] = archived{Meta: api.Meta{Address: "store", Retrieval: "http", ExpiresAt: now + 300}, Evidence: archivedRows}
	query := api.Recovery{Session: root.Session, Harness: root.Harness, Anchor: trace + "/" + job.Span}
	check := func(node, ns string, status int) {
		t.Helper()
		raw, _ := json.Marshal(query)
		req := httptest.NewRequest("POST", "/sdk/recover", bytes.NewReader(raw))
		req.Header.Set("Bard-Node", node)
		req.Header.Set("Bard-Namespace", ns)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("got %d want %d: %s", w.Code, status, w.Body.String())
		}
		if status == 200 {
			var rows []api.Observation
			if json.Unmarshal(w.Body.Bytes(), &rows) != nil || len(rows) != 4 {
				t.Fatal(w.Body.String())
			}
			for _, e := range rows {
				if e.Trace != trace || e.Span == other.Span || e.Span == otherJob.Span || e.RecordedAt != root.RecordedAt {
					t.Fatal(e)
				}
			}
		}
	}
	check("app", "prod", 200)
	check("app", "other", 409)
	check("other", "prod", 403)
	query.Anchor = trace + "/" + receipt.Span
	check("app", "prod", 200)
	query.Harness = "x-other"
	check("app", "prod", 409)
	query.Harness = root.Harness
	conflict := job
	conflict.Span = "7777777777777777"
	s.nodes["prod/app/stream"] = lease{until: time.Now().Add(time.Minute), Registration: api.Registration{Observations: []api.Observation{conflict}}}
	check("app", "prod", 409)
	delete(s.nodes, "prod/app/stream")
	s.cfg.CallTTLSeconds = 1
	check("app", "prod", 409)
}
