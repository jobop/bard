package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/jobop/bard/internal/api"
	"github.com/jobop/bard/internal/discovery"
)

func TestNamespaceDirectSDK(t *testing.T) {
	s, err := New(api.Config{Auth: api.Auth{Mode: "none"}, Archives: map[string]string{"prod": "store:7401"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	post := func(ns, path string, value any, want int) discovery.Delivery {
		data, _ := json.Marshal(value)
		r := httptest.NewRequest("POST", path, bytes.NewReader(data))
		r.Header.Set("Bard-Node", "team")
		r.Header.Set("Bard-Namespace", ns)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var d discovery.Delivery
		if w.Code != want || want == 200 && json.Unmarshal(w.Body.Bytes(), &d) != nil {
			t.Errorf("%s: got %d %s, want %d", path, w.Code, w.Body.String(), want)
		}
		return d
	}
	// Neither endpoint accepts a session payload on the metadata path.
	for _, path := range []string{"/sdk/prepare", "/sdk/lifecycle", "/sdk/upstream"} {
		post("prod", path, map[string]string{"data": "private snapshot"}, 400)
	}
	const route = "/sdk/lifecycle"
	req := discovery.Lifecycle{Op: "open", Alias: "root", Harness: "x-app"}
	root := post("prod", route, req, 200)
	req.Op, req.Headers = "dispatch", root.Headers
	post("dev", route, req, 409)
	const total = 24
	jobs := make([]discovery.Delivery, total)
	var wg sync.WaitGroup
	for i := range jobs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			jobs[i] = post("prod", route, req, 200)
		}()
	}
	wg.Wait()
	seen := map[string]bool{}
	for _, job := range jobs {
		if job.Span == "" || seen[job.Span] {
			t.Fatal("duplicate or missing dispatch")
		}
		seen[job.Span] = true
		recv := discovery.Lifecycle{Op: "receive", Harness: req.Harness, Alias: req.Alias, Headers: job.Headers}
		first := post("prod", route, recv, 200)
		if again := post("prod", route, recv, 200); again.Span != first.Span {
			t.Fatal("duplicate receipt changed identity")
		}
	}
	if len(s.nodes) != 1 {
		t.Fatal("unexpected stream count")
	}
	for _, stream := range s.nodes {
		if len(stream.Observations) != 1+2*total {
			t.Fatal("lost events")
		}
		for i, e := range stream.Observations {
			if e.Sequence != int64(i) {
				t.Fatal("sequence gap", e)
			}
		}
	}
}
