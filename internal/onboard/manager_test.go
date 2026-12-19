package onboard

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jobop/bard/internal/harness"
)

func sandbox(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("PATH", home)
	for _, key := range []string{"DSH_HOME", "PI_CODING_AGENT_DIR", "XDG_CONFIG_HOME"} {
		t.Setenv(key, "")
	}
	return home
}

func getPlan(t *testing.T, name string, remove bool) Plan {
	t.Helper()
	plans, err := Plans([]string{name}, remove)
	if err != nil || len(plans) != 1 {
		t.Fatalf("plans: %v, %v", plans, err)
	}
	return plans[0]
}

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := regular(path)
	if err != nil || !same(got, want) {
		t.Fatalf("unexpected file state: %s: %v", path, err)
	}
}

func TestDetectAndReconcile(t *testing.T) {
	home := sandbox(t)
	exe := filepath.Join(home, "pi")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	put(t, exe, nil)
	if err := os.Chmod(exe, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "conf"))
	put(t, filepath.Join(home, "conf", "opencode", "config"), nil)
	plans, err := Plans(nil, false)
	status := map[string]string{}
	for _, plan := range plans {
		status[plan.Name] = plan.Status
	}
	if err != nil || status["pi"] != "install" || status["opencode"] != "install" || status["dsh"] != "not detected" {
		t.Fatalf("detection: %v %v", plans, err)
	}
	for _, p := range plans {
		if p.Status != "install" {
			continue
		}
		if err := p.Apply(); err != nil {
			t.Fatal(err)
		}
		if getPlan(t, p.Name, false).Status != "ready" {
			t.Fatal("install was not idempotent")
		}
		skill := filepath.Join(p.Root, "skills/bard/SKILL.md")
		if err := os.Remove(skill); err != nil {
			t.Fatal(err)
		}
		repair := getPlan(t, p.Name, false)
		if repair.Status != "update" || repair.Apply() != nil {
			t.Fatal("failed to repair missing skill")
		}
		put(t, skill, []byte("custom"))
		for _, remove := range []bool{false, true} {
			if getPlan(t, p.Name, remove).Apply() == nil {
				t.Fatal("modified skill not protected")
			}
			check(t, skill, []byte("custom"))
		}
	}
}

func TestProfileRoundtrip(t *testing.T) {
	for _, input := range []string{"", "# Comments\n[]\n", "- id: my-plugin\n  disabled: !!js \"true\""} {
		home := sandbox(t)
		patch := filepath.Join(home, ".dsh/profiles/headless/cordis.patch.yml")
		put(t, patch, []byte(input))
		if err := getPlan(t, "dsh", false).Apply(); err != nil {
			t.Fatal(err)
		}
		check(t, patch+".before-bard", []byte(input))
		if getPlan(t, "dsh", false).Status != "ready" {
			t.Fatal("duplicate registration")
		}
		if err := getPlan(t, "dsh", true).Apply(); err != nil {
			t.Fatal(err)
		}
		check(t, patch, []byte(input))
		check(t, patch+".before-bard", nil)
	}
}

func TestRefuseProfileConflict(t *testing.T) {
	for _, s := range []string{"[invalid", "configuration: {}", "- insert:\n    - id: bard-otel\n      name: something-else\n", "- id: settings\n---\n[]"} {
		a, _ := harness.Lookup("dsh")
		if _, err := a.Patch([]byte(s)); err == nil {
			t.Fatalf("accepted %q", s)
		}
	}
}

func TestOwnershipAndRollback(t *testing.T) {
	home := sandbox(t)
	bundle, err := assets()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".pi", "agent")
	plugin := filepath.Join(root, "extensions/bard.js")
	skill := filepath.Join(root, "skills/bard/SKILL.md")
	put(t, plugin, bundle["pi.js"])
	plan := getPlan(t, "pi", false)
	if err := plan.Apply(); err != nil {
		t.Fatal(err)
	}
	if err := getPlan(t, "pi", true).Apply(); err != nil {
		t.Fatal(err)
	}
	check(t, plugin, bundle["pi.js"])
	check(t, skill, nil)
	plan = getPlan(t, "pi", false)
	last := plan.Changes[len(plan.Changes)-1].path
	put(t, last, []byte("concurrent"))
	if err := plan.Apply(); err == nil {
		t.Fatal("concurrent change was ignored")
	}
	check(t, skill, nil)
	check(t, last, []byte("concurrent"))
}

func TestEmbeddedSkill(t *testing.T) {
	b, err := assets()
	if err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile("../../skills/bard/SKILL.md")
	if err != nil || !bytes.Equal(src, b["SKILL.md"]) {
		t.Fatal("rebuild the embedded plugin package")
	}
}

func TestSharedSkillAndProfileBackups(t *testing.T) {
	home := sandbox(t)
	root := filepath.Join(home, ".dsh")
	for _, profile := range []string{"tui", "headless"} {
		patch := filepath.Join(root, "profiles", profile, "cordis.patch.yml")
		put(t, patch, []byte("# "+profile+"\n"))
		plans, err := Plans([]string{"dsh", "--profile", profile}, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := plans[0].Apply(); err != nil {
			t.Fatal(err)
		}
		check(t, patch+".before-bard", []byte("# "+profile+"\n"))
	}
	if err := getPlan(t, "dsh", true).Apply(); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{"tui", "headless"} {
		patch := filepath.Join(root, "profiles", profile, "cordis.patch.yml")
		check(t, patch, []byte("# "+profile+"\n"))
		check(t, patch+".before-bard", nil)
	}
	check(t, filepath.Join(root, "skills/bard/SKILL.md"), nil)
}
