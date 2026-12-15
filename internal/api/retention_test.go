package api

import "testing"

func TestTrimKeepsRootOfLiveDispatch(t *testing.T) {
	rows := []Observation{
		{Trace: "t", Span: "root", Kind: "open", RecordedAt: 1},
		{Trace: "t", Span: "old", Parent: "root", Kind: "dispatch", RecordedAt: 2},
		{Trace: "t", Span: "worker", Parent: "old", Kind: "open", RecordedAt: 2},
		{Trace: "t", Span: "new", Parent: "root", Kind: "dispatch", RecordedAt: 4},
	}
	rows = TrimObservations(rows, 2)
	if len(rows) != 2 || rows[0].Span != "root" || rows[1].Span != "new" {
		t.Fatal(rows)
	}
	if len(TrimObservations(rows, 4)) != 0 {
		t.Fatal("expired trace not released")
	}
}
