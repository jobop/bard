// Package harness owns built-in agent integrations and their native session formats.
package harness

import (
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

//go:embed *.json
var manifests embed.FS

type Location struct{ Env, Base, Path string }

func (l Location) Resolve(home string) string {
	base := os.Getenv(l.Env)
	if !filepath.IsAbs(base) {
		base = filepath.Join(home, l.Base)
	}
	return filepath.Join(base, l.Path)
}

type Manifest struct {
	Name, Executable, Flag              string
	Config, Source                      Location
	Plugin, Skill, Profile, Package     string
	InvocationEnv, TraceEnv, BaggageEnv string
}

// Adapter callbacks are compiled with Bard. Neither OTLP nor a session can
// select code, supply an installation destination or change a source root.
type Adapter struct {
	Manifest
	Format string
	Parse  func([]byte, emit) error
	Native func([]byte) ([]byte, int, error)
	Store  SessionStore
	Patch  func([]byte) ([]byte, error)
	Probe  func(root string) bool
}

func (a Adapter) Detected(home string) bool {
	root := a.Config.Resolve(home)
	if a.Probe != nil {
		return a.Probe(root)
	}
	if _, err := exec.LookPath(a.Executable); err == nil {
		return true
	}
	info, err := os.Stat(root)
	return err == nil && info.IsDir()
}

var registry = map[string]Adapter{}
var validName = regexp.MustCompile("^[a-z][a-z0-9-]{0,47}$")

// Register only at package initialization. Fail closed on broken integrations.
func register(name string, a Adapter) {
	data, err := manifests.ReadFile(name + ".json")
	if err != nil || json.Unmarshal(data, &a.Manifest) != nil || a.Name != name {
		panic("invalid manifest: " + name)
	}
	if err := validate(a); err != nil {
		panic(err)
	}
	registry[name] = a
}

func validate(a Adapter) error {
	if a.Store == nil || a.Store.Validate() != nil || !validName.MatchString(a.Name) || !validName.MatchString(a.Flag) || a.Executable == "" || a.Parse == nil || a.Native == nil ||
		(a.Format != "native-json" && a.Format != "native-jsonl") || (a.Profile != "") != (a.Patch != nil) {
		return fmt.Errorf("invalid adapter %q", a.Name)
	}
	for _, l := range []Location{a.Config, a.Source} {
		if !filepath.IsLocal(l.Base) || (l.Path != "" && !filepath.IsLocal(l.Path)) {
			return fmt.Errorf("invalid root for %s", a.Name)
		}
	}
	seen := map[string]bool{}
	for _, p := range []string{a.Plugin, a.Skill, a.Package, a.Profile} {
		if p == "" {
			continue
		}
		if !filepath.IsLocal(p) || p != filepath.ToSlash(filepath.Clean(p)) || p == "." || seen[p] {
			return fmt.Errorf("invalid installation path %q", p)
		}
		seen[p] = true
	}
	if a.Plugin == "" || a.Skill == "" {
		return fmt.Errorf("missing plugin or skill path for %s", a.Name)
	}
	for _, other := range registry {
		if a.Name == other.Name || a.Flag == other.Flag {
			return fmt.Errorf("duplicate adapter or flag: %s", a.Name)
		}
	}
	return nil
}

// Runtime adapters report portable JSON. A wire ID never selects an executable.
func External(name string) bool {
	return len(name) > 2 && strings.HasPrefix(name, "x-") && validName.MatchString(name)
}

func Lookup(name string) (Adapter, bool) {
	a, ok := registry[name]
	return a, ok
}

func Names() []string {
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Read the trace and invocation as one carrier. A root with an empty
// invocation must not fall back to an inherited ancestor.
func Carrier() (string, string) {
	trace, id, _ := CallContext()
	return trace, id
}

func CallContext() (string, string, string) {
	for _, name := range Names() {
		a, _ := Lookup(name)
		if a.InvocationEnv == "" {
			continue
		}
		parent, invocation := os.Getenv(a.TraceEnv), os.Getenv(a.InvocationEnv)
		if parent != "" || invocation != "" {
			return parent, invocation, os.Getenv(a.BaggageEnv)
		}
	}
	return os.Getenv("BARD_TRACEPARENT"), os.Getenv("BARD_INVOCATION"), os.Getenv("BARD_BAGGAGE")
}

func Invocation() string {
	_, id := Carrier()
	return id
}
