package api

import (
	"errors"
	"strings"

	"go.opentelemetry.io/otel/baggage"
)

const LoadUpstreamKey = "bard.load_upstream"

// Only a valid opt-out can narrow local policy. Never forward other entries.
func BaggageDisablesReads(header string) bool {
	if header == "" || len(header) > 8192 {
		return false
	}
	for _, entry := range strings.Split(header, ",") {
		b, err := baggage.Parse(strings.TrimSpace(entry))
		if err == nil && b.Member(LoadUpstreamKey).Value() == "false" {
			return true
		}
	}
	return false
}

var ErrLoadDisabled = errors.New("upstream loading disabled")
var ErrPublishDisabled = errors.New("session publication disabled")

func (c Config) Publishes() bool     { return c.PublishSessions == nil || *c.PublishSessions }
func (c Config) LoadsUpstream() bool { return c.LoadUpstream == nil || *c.LoadUpstream }
