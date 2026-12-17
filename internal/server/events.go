package server

import (
	"encoding/json"
	"strings"

	"github.com/jobop/bard/internal/api"
)

// e- is reserved: the public stream parameter only accepts 64 hex digits.
// SameEvent ignores recording time. Retain conflicting variants so the join
// can reject an ambiguous span instead of selecting a winner by arrival time.
func eventRecord(owner string, e api.Observation) (string, api.Registration) {
	reg := api.Registration{Stamp: max(1, e.RecordedAt*1_000_000), Observations: []api.Observation{e}}
	e.RecordedAt = 0
	data, _ := json.Marshal(e)
	return owner + "/e-" + api.Digest(data), reg
}

func isEventKey(key string) bool {
	const width = 67
	return len(key) > width && strings.HasPrefix(key[len(key)-width:], "/e-") && api.Version.MatchString(key[len(key)-64:])
}
