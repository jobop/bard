package api

import (
	"encoding/json"
	"fmt"
)

type EventLog struct {
	Schema  string            `json:"schema"`
	Harness string            `json:"harness"`
	Events  []json.RawMessage `json:"events"`
}

// AppendEvent builds the same snapshot for HTTP, embedded and S3 stores.
// Rebuild an exact replay and let the Store compare the digest and ACL.
func AppendEvent(m Meta, data, body []byte, revision int64) ([]byte, error) {
	const schema = "bard.events.v1"
	seq := m.Revision
	if seq < 1 || seq > 1<<53-1 || m.Format != "session-json" || !json.Valid(data) {
		return nil, fmt.Errorf("invalid event")
	}
	var log EventLog
	if seq > 1 {
		if json.Unmarshal(body, &log) != nil || log.Schema != schema || log.Harness != m.Harness || int64(len(log.Events)) != revision || (revision != seq && revision != seq-1) {
			return nil, fmt.Errorf("409: event sequence or source mismatch")
		}
		log.Events = log.Events[:seq-1]
	}
	log.Schema, log.Harness = schema, m.Harness
	log.Events = append(log.Events, json.RawMessage(data))
	return json.Marshal(log)
}
