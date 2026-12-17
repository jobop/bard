package extension

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"strings"

	"github.com/jobop/bard/internal/api"
)

type rule struct {
	Node      string       `json:"node"`
	Namespace string       `json:"namespace"`
	Harness   string       `json:"harness"`
	Match     api.Metadata `json:"match"`
}

func (r rule) applies(c Context) bool {
	return (r.Node == "" || r.Node == c.Node) && (r.Namespace == "" || r.Namespace == c.Namespace)
}

func (r rule) matches(h string, fields api.Metadata) bool {
	if r.Harness != "" && r.Harness != h {
		return false
	}
	for k, want := range r.Match {
		if got, ok := fields[k]; !ok || got != want {
			return false
		}
	}
	return true
}

type setOptions struct {
	rule
	Values api.Metadata `json:"values"`
}

func decode(raw json.RawMessage, dst any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	return d.Decode(dst)
}

func settings(raw json.RawMessage) (setOptions, error) {
	var opt setOptions
	if err := decode(raw, &opt); err != nil {
		return opt, err
	}
	if len(opt.Values) == 0 {
		return opt, fmt.Errorf("values required")
	}
	return opt, nil
}

func init() {
	RegisterReporter("set", func(raw json.RawMessage) (Reporter, error) {
		opt, err := settings(raw)
		if err != nil {
			return nil, err
		}
		return func(c Context, r Report, m api.Metadata) error {
			if opt.applies(c) && opt.matches(r.Harness, m) {
				maps.Copy(m, opt.Values)
			}
			return nil
		}, nil
	})
	RegisterRowProcessor("set", func(raw json.RawMessage) (Processor, error) {
		opt, err := settings(raw)
		if err != nil {
			return nil, err
		}
		return func(c Context, v *View) error {
			if !opt.applies(c) {
				return nil
			}
			for _, s := range v.Sessions {
				if s.Readable && opt.matches(s.Harness, s.Metadata) {
					maps.Copy(s.Metadata, opt.Values)
				}
			}
			return nil
		}, nil
	})
	RegisterRowProcessor("filter", func(raw json.RawMessage) (Processor, error) {
		var opt struct {
			rule
			Mode      string `json:"mode"`
			KeepLocal bool   `json:"keepLocal"`
			Readable  *bool  `json:"readable"`
		}
		if err := decode(raw, &opt); err != nil {
			return nil, err
		}
		if opt.Mode != "include" && opt.Mode != "exclude" {
			return nil, fmt.Errorf("mode must be include or exclude")
		}
		if len(opt.Match) == 0 && opt.Harness == "" && opt.Readable == nil {
			return nil, fmt.Errorf("filter requires match, harness or readable")
		}
		return func(c Context, v *View) error {
			if !opt.applies(c) {
				return nil
			}
			for id, s := range v.Sessions {
				if opt.KeepLocal && strings.HasPrefix(id, c.Node+"/") {
					continue
				}
				matched := opt.matches(s.Harness, s.Metadata) && (opt.Readable == nil || *opt.Readable == s.Readable)
				if matched == (opt.Mode == "exclude") {
					delete(v.Sessions, id)
				}
			}
			return nil
		}, nil
	})
}
