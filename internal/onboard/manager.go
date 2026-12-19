// Package onboard manages user-level Bard plugins independently of session sharing.
package onboard

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jobop/bard/internal/harness"
)

type target struct {
	name, root string
	files      map[string]string
	adapter    harness.Adapter
	profile    string
}

func targets(home string) []target {
	var list []target
	for _, name := range harness.Names() {
		a, _ := harness.Lookup(name)
		files := map[string]string{a.Plugin: name + ".js", a.Skill: "SKILL.md"}
		if a.Profile != "" {
			files[a.Profile] = "profile"
		}
		if a.Package != "" {
			files[a.Package] = "package.json"
		}
		list = append(list, target{name, a.Config.Resolve(home), files, a, ""})
	}
	return list
}

type receipt struct {
	Root     string
	Hashes   map[string]string
	Backup   string
	Backups  map[string]string
	Profiles []string
}
type change struct {
	path          string
	before, after []byte
}
type Plan struct {
	Name, Root, Status string
	Changes            []change
}

func regular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("expected a regular file: %s", path)
	}
	return os.ReadFile(path)
}

func hash(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }

func same(a, b []byte) bool { return (a == nil) == (b == nil) && bytes.Equal(a, b) }

var validProfile = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]*$`)

// Only expand validated profile names within the adapter's fixed paths.
// A single receipt owns the shared Skill across all profiles.
func (t target) expand(r *receipt, explicit bool) error {
	if t.adapter.Profile == "" {
		return nil
	}
	if r.Backups == nil {
		r.Backups = map[string]string{}
	}
	if r.Backup != "" {
		r.Backups[t.adapter.Profile] = r.Backup
		r.Backup = ""
	}
	if len(r.Profiles) == 0 && len(r.Hashes) != 0 {
		r.Profiles = []string{"headless"}
	}
	profile := t.profile
	if profile == "" && (explicit || len(r.Profiles) == 0) {
		profile = "headless"
	}
	if profile != "" && !slices.Contains(r.Profiles, profile) {
		r.Profiles = append(r.Profiles, profile)
	}
	for _, name := range r.Profiles {
		if !validProfile.MatchString(name) {
			return fmt.Errorf("invalid profile")
		}
	}
	for _, rel := range []string{t.adapter.Profile, t.adapter.Package, t.adapter.Plugin} {
		key := t.files[rel]
		if strings.HasPrefix(rel, "profiles/headless/") {
			delete(t.files, rel)
			for _, name := range r.Profiles {
				t.files[strings.Replace(rel, "profiles/headless/", "profiles/"+name+"/", 1)] = key
			}
		}
	}
	return nil
}

func inspect(home string, t target, bundle map[string][]byte, remove, explicit bool) (Plan, error) {
	p := Plan{Name: t.name, Root: t.root}
	state := filepath.Join(home, ".bard", "integrations", t.name+".json")
	raw, err := regular(state)
	if err != nil {
		return p, err
	}
	if raw == nil && remove {
		p.Status = "not managed"
		return p, nil
	}
	if raw == nil && !explicit {
		if !t.adapter.Detected(home) {
			p.Status = "not detected"
			return p, nil
		}
	}
	r := receipt{Root: t.root, Hashes: map[string]string{}}
	if raw != nil {
		if err := json.Unmarshal(raw, &r); err != nil || r.Hashes == nil || r.Root != t.root {
			return p, fmt.Errorf("check installation record %s and configured root", state)
		}
	}

	if err := t.expand(&r, explicit && !remove); err != nil {
		return p, err
	}
	add := func(path string, old, new []byte) {
		p.Changes = append(p.Changes, change{path, old, new})
	}
	for rel, key := range t.files {
		path := filepath.Join(t.root, rel)
		old, err := regular(path)
		if err != nil {
			return p, err
		}
		digest, owned := r.Hashes[rel]
		if owned && old != nil && hash(old) != digest {
			return p, fmt.Errorf("locally modified: %s", path)
		}
		if remove {
			if !owned {
				continue
			}
			var original []byte
			if key == "profile" && r.Backups[rel] != "" {
				backup := path + ".before-bard"
				original, err = regular(backup)
				if err != nil || original == nil || hash(original) != r.Backups[rel] {
					return p, fmt.Errorf("missing or modified backup: %s", backup)
				}
				add(backup, original, nil)
			}
			if !same(old, original) {
				add(path, old, original)
			}
			continue
		}
		next := bundle[key]
		if key == "profile" {
			next, err = t.adapter.Patch(old)
			if err != nil {
				return p, fmt.Errorf("%s: %w", path, err)
			}
			if !same(old, next) && old != nil {
				backup := path + ".before-bard"
				if b, e := regular(backup); e != nil || b != nil {
					return p, fmt.Errorf("cannot reserve backup: %s", backup)
				}
				add(backup, nil, old)
				r.Backups[rel] = hash(old)
			}
		} else if !owned && old != nil && !same(old, next) {
			return p, fmt.Errorf("existing file: %s", path)
		}
		if same(old, next) {
			continue
		}
		add(path, old, next)
		r.Hashes[rel] = hash(next)
	}
	if remove {
		add(state, raw, nil)
		p.Status = "remove"
	} else if len(p.Changes) > 0 {
		next, err := json.Marshal(r)
		if err != nil {
			return p, err
		}
		if !same(raw, next) {
			add(state, raw, next)
		}
		p.Status = "install"
		if raw != nil {
			p.Status = "update"
		}
	} else if raw == nil {
		p.Status = "installed externally"
	} else {
		p.Status = "ready"
	}
	return p, nil
}

func Plans(names []string, remove bool) ([]Plan, error) {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return nil, fmt.Errorf("an absolute HOME is required")
	}
	bundle, err := assets()
	if err != nil {
		return nil, err
	}
	profile := ""
	if !remove && len(names) == 3 && names[1] == "--profile" {
		a, ok := harness.Lookup(names[0])
		if !ok || a.Profile == "" || !validProfile.MatchString(names[2]) {
			return nil, fmt.Errorf("invalid harness or profile")
		}
		profile, names = names[2], names[:1]
	}
	requested := map[string]bool{}
	for _, n := range names {
		requested[n] = true
	}
	var plans []Plan
	for _, t := range targets(home) {
		if len(names) > 0 && !requested[t.name] {
			continue
		}
		delete(requested, t.name)
		t.profile = profile
		plan, err := inspect(home, t, bundle, remove, len(names) > 0)
		if err != nil {
			plan.Changes = nil
			plan.Status = "conflict: " + err.Error()
		}
		plans = append(plans, plan)
	}
	if len(requested) > 0 {
		return nil, fmt.Errorf("supported harnesses: %s", strings.Join(harness.Names(), " "))
	}
	return plans, nil
}

func (p Plan) Conflict() bool { return strings.HasPrefix(p.Status, "conflict:") }

func write(c change) error {
	current, err := regular(c.path)
	if err != nil {
		return err
	}
	if !same(current, c.before) {
		return fmt.Errorf("changed during setup: %s", c.path)
	}
	if c.after == nil {
		return os.Remove(c.path)
	}
	dir := filepath.Dir(c.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".bard-setup-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(c.after)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	if c.before == nil {
		return os.Link(f.Name(), c.path)
	}
	return os.Rename(f.Name(), c.path)
}

// Roll back a partially installed harness on ordinary filesystem errors.
func (p Plan) Apply() error {
	if p.Conflict() {
		return fmt.Errorf("%s", p.Status)
	}
	for i, c := range p.Changes {
		if err := write(c); err != nil {
			for j := i - 1; j >= 0; j-- {
				prev := p.Changes[j]
				if e := write(change{prev.path, prev.after, prev.before}); e != nil {
					err = fmt.Errorf("%w; rollback: %v", err, e)
				}
			}
			return err
		}
	}
	return nil
}
