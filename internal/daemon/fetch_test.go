package daemon

import (
	"github.com/jobop/bard/internal/api"
	"os"
	"strings"
	"testing"
)

func TestAtomicCache(t *testing.T) {
	path := t.TempDir() + "/test.json"
	m := api.Meta{Version: api.Digest([]byte("good")), Size: 4}
	if _, e := saveFile(path, m, strings.NewReader("good")); e != nil {
		t.Fatal(e)
	}
	if _, e := saveFile(path, m, strings.NewReader("evil")); e == nil {
		t.Fatal("accepted wrong digest")
	}
	if _, ok := validCache(path, m); !ok {
		t.Fatal("lost valid cache")
	}
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, ok := validCache(path, m); ok {
		t.Fatal("unsafe permissions")
	}
}
