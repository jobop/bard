package server

import (
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestArchiveEvidenceScope(t *testing.T) {
	const trace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	root := api.Observation{Trace: trace, Span: "1111111111111111", Kind: "open", Session: "a/x", Harness: "pi"}
	shell := api.Observation{Trace: trace, Span: "2222222222222222", Parent: root.Span, Kind: "dispatch", Session: "a/x", Harness: "pi"}
	child := api.Observation{Trace: trace, Span: "3333333333333333", Parent: shell.Span, Kind: "open", Session: "b/y", Harness: "dsh"}
	s := Registry{cfg: api.Config{}, nodes: map[string]lease{"two/b": {Registration: api.Registration{Observations: []api.Observation{child}}}}}
	p := api.Publication{Session: "a/x", Meta: api.Meta{Harness: "pi"}, Evidence: []api.Observation{root, shell}}
	record, ok := s.retain(p, "a", "one")
	if !ok || len(record.Evidence) != 1 || record.Evidence[0].Span != root.Span {
		t.Fatal(record)
	}

	s.nodes["one/b"] = s.nodes["two/b"]
	delete(s.nodes, "two/b")
	record, ok = s.retain(p, "a", "one")
	if !ok || len(record.Evidence) != 3 {
		t.Fatal(record)
	}

	var restored []api.Observation
	s.restore("one", record, &restored)
	if len(restored) != 3 {
		t.Fatal(restored)
	}
	p.Evidence = append(p.Evidence, child)
	if _, ok = s.retain(p, "a", "one"); ok {
		t.Fatal("accepted another node's evidence")
	}
	p.Evidence[2] = shell
	p.Evidence[2].Trace = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	if _, ok = s.retain(p, "a", "one"); ok {
		t.Fatal("accepted an unrelated trace")
	}
}

func TestCatalogSeparatesTrustModes(t *testing.T) {
	path := t.TempDir() + "/catalog.json"
	cfg := api.Config{Auth: api.Auth{Mode: "none"}, Archives: map[string]string{"default": "localhost:8081"}, Catalog: path}
	s, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := api.Publication{Session: "a/x", Meta: api.Meta{Harness: "pi", Address: "localhost:8081", Version: "v"}}
	s.saved = map[string]archived{"default/a/x": {Open: true, Meta: p.Meta}}
	record, ok := s.retain(p, "a", "default")
	if !ok || !record.Open {
		t.Fatal("lost mode on repeat publication")
	}
	if err = save(path, s.saved); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err = s.LoadCatalog(); err != nil {
		t.Fatal(err)
	}
	if err = save(path, map[string]archived{"default/a/x": {Meta: p.Meta}}); err != nil {
		t.Fatal(err)
	}
	if err = s.LoadCatalog(); err == nil {
		t.Fatal("accepted mixed trust catalog")
	}
}

func TestReplayedPublicationCannotExtendLifetime(t *testing.T) {
	root := api.Observation{Trace: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Span: "1111111111111111", Kind: "open", Session: "a/entry", Harness: "pi", RecordedAt: 1}
	old := archived{Meta: api.Meta{Harness: "pi"}, Evidence: []api.Observation{root}}
	s := Registry{saved: map[string]archived{"t/a/entry": old}}
	root.RecordedAt = 300
	pub := api.Publication{Session: root.Session, Meta: old.Meta, Evidence: []api.Observation{root}}
	got, ok := s.retain(pub, "a", "t")
	if !ok || len(got.Evidence) != 1 || got.Evidence[0].RecordedAt != 1 {
		t.Fatal("replay renewed the original event", got.Evidence)
	}
}

func TestTakeoverKeepsPublishedInvocationBeforeRegistration(t *testing.T) {
	const trace = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	open := api.Observation{Trace: trace, Span: "1111111111111111", Parent: "2222222222222222", Kind: "open", Session: "team/job", Harness: "x-worker", RecordedAt: 100}
	original := api.Meta{Harness: open.Harness, Address: "store:7401", Format: "session-json", Revision: 2, Version: api.Digest([]byte("before")), ExpiresAt: 253402300799}
	for _, tc := range []struct {
		name   string
		change func(*api.Publication, *archived)
		want   int
	}{
		{"same session", func(*api.Publication, *archived) {}, 1},
		{"expired", func(_ *api.Publication, old *archived) { old.Meta.ExpiresAt = 1 }, 0},
		{"HTTP alias", func(p *api.Publication, old *archived) {
			p.Meta.Retrieval, old.Meta.Retrieval = "http", "http"
			p.Meta.Address = "gateway:443/api"
		}, 1},
		{"different S3 location", func(p *api.Publication, old *archived) {
			p.Meta.Retrieval, old.Meta.Retrieval = "s3", "s3"
			p.Meta.Address = "s3:" + api.Digest([]byte("other"))
			old.Meta.Address = "s3:" + api.Digest([]byte("old"))
		}, 0},
		{"other harness", func(p *api.Publication, _ *archived) { p.Meta.Harness = "x-other" }, 0},
		{"new trace", func(p *api.Publication, _ *archived) {
			next := open
			next.Trace = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			p.Evidence = []api.Observation{next}
		}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := archived{Meta: original, Evidence: []api.Observation{open}}
			pub := api.Publication{Session: open.Session, Meta: old.Meta}
			pub.Meta.Version, pub.Meta.Revision = api.Digest([]byte("after")), 3
			tc.change(&pub, &old)
			// The worker exited after /publish but before its first event batch.
			reg := Registry{saved: map[string]archived{"demo/team/job": old}}
			got, ok := reg.retain(pub, "team", "demo")
			if !ok || len(got.Evidence) != tc.want {
				t.Fatalf("takeover evidence: %+v", got.Evidence)
			}
			if tc.want != 0 {
				expected := open
				if len(pub.Evidence) > 0 {
					expected = pub.Evidence[0]
				}
				if !got.Evidence[0].SameEvent(expected) || got.Evidence[0].RecordedAt != expected.RecordedAt {
					t.Fatalf("unexpected inherited event: %+v", got.Evidence)
				}
			}
		})
	}
}
