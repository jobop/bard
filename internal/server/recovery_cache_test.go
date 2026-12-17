package server

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jobop/bard/internal/api"
)

func TestArchiveRepairChangesCachedVersion(t *testing.T) {
	s := isolatedReplica(t, t.TempDir(), "policy", false)
	s.cfg.Archives = map[string]string{"test": "archive:1234"}
	localRequest(t, s, "b", "/register", firstReport, 200)
	end := time.Now().Add(time.Hour)
	repair := func(desc string) {
		m := api.Meta{Harness: "pi", Provider: "pi", Version: api.Digest([]byte(desc)), Count: 1, Address: "archive:1234", Retrieval: "http", Description: desc, ExpiresAt: end.Unix()}
		data, err := json.Marshal(archived{Open: true, Meta: m})
		if err != nil {
			t.Fatal(err)
		}
		r := rowChange{key: "archives/test/a/job", rev: 7, data: data, until: end.UnixMicro()}
		if err = s.mergeDirectory(false, []rowChange{r}); err != nil {
			t.Fatal(err)
		}
	}
	repair("old")
	old := readTopology(t, s, "b", "")
	repair("new")
	for _, since := range []string{"", old.Version} {
		g := readTopology(t, s, "b", since)
		if g.Unchanged || g.Version == old.Version || g.Sessions["a/job"].Description != "new" {
			t.Fatal("stale repair", g)
		}
	}
}

func TestNamespaceReuseAfterSweep(t *testing.T) {
	s, err := New(api.Config{Auth: api.Auth{Mode: "none"}})
	if err != nil {
		t.Fatal(err)
	}
	create := func(namespace string) {
		for _, path := range []string{"/register", "/topology"} {
			w := httptest.NewRecorder()
			r := httptest.NewRequest("POST", path, strings.NewReader(firstReport))
			r.Header.Set("Bard-Node", "a")
			r.Header.Set("Bard-Namespace", namespace)
			s.ServeHTTP(w, r)
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body)
			}
		}
	}
	for i := range 1500 {
		create(fmt.Sprintf("team%d", i))
	}
	create("test")
	old := readTopology(t, s, "a", "")
	s.expireLeases(time.Now().Add(4 * 24 * time.Hour))
	if len(s.nodes)+len(s.ages)+len(s.revisions)+len(s.responses.views)+s.responses.bytes != 0 {
		t.Fatal("orphaned namespace state")
	}
	create("test")
	if readTopology(t, s, "a", old.Version).Unchanged {
		t.Fatal("recycled a stale version")
	}
}
