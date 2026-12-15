package api

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
)

// The byte limit on the reconstructed report also applies to deltas.
// Count limits bound in-memory indexes even for very small records.
const MaxNodeSessions = 8192
const MissingBase = "registration base missing"

// Events form an ordered subsequence of the previous report followed by
// newly observed spans. Drop indexes always refer to the immutable base.
type RegistrationDelta struct {
	Base   int64           `json:"base"`
	Stamp  int64           `json:"stamp"`
	Digest string          `json:"digest"`
	Upsert map[string]Meta `json:"upsert,omitempty"`
	Remove []string        `json:"remove,omitempty"`
	Drop   []int           `json:"drop,omitempty"`
	Append []Observation   `json:"append,omitempty"`
}

// The registry assigns expiry. A fingerprint covers all publisher-owned
// fields, including event order and ACLs, even across replica switches.
func ReportDigest(r Registration) (string, error) {
	r.Sessions = maps.Clone(r.Sessions)
	for id, m := range r.Sessions {
		m.ExpiresAt = 0
		r.Sessions[id] = m
	}
	raw, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	if len(raw) > MaxRegistration {
		return "", errors.New("registration exceeds byte limit")
	}
	return Digest(raw), nil
}

func DiffRegistration(prev, next Registration) (RegistrationDelta, bool) {
	if prev.Stamp <= 0 || next.Stamp <= prev.Stamp || next.Address != prev.Address || next.Recovered != prev.Recovered {
		return RegistrationDelta{}, false
	}
	d := RegistrationDelta{Base: prev.Stamp, Stamp: next.Stamp, Upsert: map[string]Meta{}}
	for id, m := range next.Sessions {
		if before, ok := prev.Sessions[id]; !ok || !reflect.DeepEqual(before, m) {
			d.Upsert[id] = m
		}
	}
	for id := range prev.Sessions {
		if _, ok := next.Sessions[id]; !ok {
			d.Remove = append(d.Remove, id)
		}
	}
	i := 0
	for j, e := range prev.Observations {
		if i < len(next.Observations) && reflect.DeepEqual(e, next.Observations[i]) {
			i++
		} else {
			d.Drop = append(d.Drop, j)
		}
	}
	d.Append = next.Observations[i:]
	hash, err := ReportDigest(next)
	if err != nil {
		return RegistrationDelta{}, false
	}
	d.Digest = hash
	// A large replacement is cheaper and more compatible as a paged full report.
	b, err := json.Marshal(d)
	return d, err == nil && len(b) <= 1<<20
}

func (d RegistrationDelta) Apply(old Registration) (Registration, bool) {
	if d.Base <= 0 || old.Stamp != d.Base || d.Stamp <= d.Base || !Version.MatchString(d.Digest) {
		return Registration{}, false
	}
	r := old
	r.Stamp = d.Stamp
	r.Sessions = maps.Clone(old.Sessions)
	if r.Sessions == nil {
		r.Sessions = map[string]Meta{}
	}
	for _, id := range d.Remove {
		delete(r.Sessions, id)
	}
	maps.Copy(r.Sessions, d.Upsert)
	if len(d.Drop) > len(old.Observations) || len(old.Observations)-len(d.Drop)+len(d.Append) > MaxObservations || len(r.Sessions) > MaxNodeSessions {
		return Registration{}, false
	}
	r.Observations = slices.Clone(old.Observations)
	keep := r.Observations[:0]
	drop := d.Drop
	for i, e := range r.Observations {
		if len(drop) > 0 && drop[0] == i {
			drop = drop[1:]
			continue
		}
		keep = append(keep, e)
	}
	if len(drop) != 0 {
		return Registration{}, false
	}
	r.Observations = append(keep, d.Append...)
	got, err := ReportDigest(r)
	return r, err == nil && got == d.Digest
}
