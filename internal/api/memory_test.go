package api

import (
	"strings"
	"testing"
)

func TestBaggageOnlyNarrowsPolicy(t *testing.T) {
	for _, value := range []string{
		"bard.load_upstream=false",
		"a=b, bard.load_upstream=false;test=value",
		"bard.load_upstream=false,bard.load_upstream=true",
		"broken,bard.load_upstream=false",
	} {
		if !BaggageDisablesReads(value) {
			t.Fatalf("missed opt-out %q", value)
		}
	}
	for _, value := range []string{
		"", "other=false", "bard.load_upstream=true", "bard.load_upstream=0",
		"bard.publish_sessions=false", "bard.load_upstream=false," + strings.Repeat("x", 8192),
	} {
		if BaggageDisablesReads(value) {
			t.Fatal("unexpected opt-out")
		}
	}
}
