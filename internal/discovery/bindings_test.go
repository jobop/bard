package discovery

import (
	"reflect"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestEvidenceLookupKeepsSharedTraceOrder(t *testing.T) {
	b := New(api.Config{})
	b.events = []api.Observation{
		{Kind: "open", Session: "a/one", Trace: "x", RecordedAt: 10},
		{Kind: "open", Session: "a/two", Trace: "y", RecordedAt: 10},
		{Kind: "open", Session: "a/one", Trace: "y", RecordedAt: 10},
		{Kind: "open", Session: "a/one", Trace: "x", RecordedAt: 10},
		{Kind: "receive", Session: "a/two", Trace: "y", RecordedAt: 10},
		{Kind: "open", Session: "a/three", Trace: "z", RecordedAt: 20},
	}
	lookup := b.EvidenceLookup()
	for _, id := range []string{"a/one", "a/two", "a/three"} {
		if got, want := lookup(id), b.Evidence(id); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s got %v, want %v", id, got, want)
		}
	}
	b.Starts(22, 10)
	if len(lookup("a/one")) != 5 || len(b.EvidenceLookup()("a/one")) != 0 {
		t.Fatal("expiry crossed snapshot boundaries")
	}
}
