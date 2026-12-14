package api

import (
	"fmt"
	"unicode/utf8"
)

type Snapshot struct {
	Session string   `json:"session"`
	Meta    Meta     `json:"meta"`
	Records []Record `json:"records"`
}

func (s Snapshot) Valid() bool {
	if !ValidID(s.Session) || !s.Meta.Valid() || s.Meta.Count != len(s.Records) || Hash(s.Records) != s.Meta.Version {
		return false
	}
	for _, r := range s.Records {
		if (r.Role != "user" && r.Role != "assistant") || utf8.RuneCountInString(r.Text) > 4096 {
			return false
		}
	}
	return true
}
func (m Meta) Valid() bool {
	if len(m.Version) != 64 || m.Count < 1 || len(m.Readers) > 512 {
		return false
	}
	for _, n := range m.Readers {
		if !Name.MatchString(n) {
			return false
		}
	}
	return m.Provider == "opencode" || m.Provider == "pi" || m.Provider == "dsh"
}
func Slice(q Query, rows []Record) (Page, error) {
	if q.Size < 1 || q.Size > 16 || q.Start < 0 || q.Start > len(rows) {
		return Page{}, fmt.Errorf("invalid page")
	}
	end := min(q.Start+q.Size, len(rows))
	p := Page{Session: q.Session, Version: q.Version, Records: rows[q.Start:end]}
	if end < len(rows) {
		p.Next = &end
	}
	return p, nil
}

type Publication struct {
	Session string `json:"session"`
	Meta    Meta   `json:"meta"`
}
