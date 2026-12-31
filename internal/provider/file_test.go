package provider

import (
	"bytes"
	"github.com/jobop/bard/internal/api"
	"github.com/klauspost/compress/zstd"
	"os"
	"strings"
	"testing"
)

func TestEffectiveNeedsLiveSession(t *testing.T) {
	for _, c := range []api.Config{
		{Sessions: map[string]api.Spec{"task": {Mode: "effective"}}},
		{AutoPublish: map[string]api.Source{"pi": {Mode: "effective"}}},
	} {
		if err := ValidateSources(c); err == nil || !strings.Contains(err.Error(), "live SDK plugin") {
			t.Fatal(err)
		}
	}
}

func TestNativeOptIn(t *testing.T) {
	for name, raw := range map[string]string{
		"pi": `{"type":"message","id":"a","message":{"role":"user","content":"hi","private":"secret"}}
`,
		"opencode": `{ "messages":[{"info":{"role":"user"},"parts":[{"type":"text","text":"hi"},{"type":"tool","text":"secret"}]}] }`,
		"dsh": `{"type":"user/message","data":{"content":"hi"}}
{"type":"tool/result","data":{"secret":true}}
`,
	} {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir() + "/session"
			data := []byte(raw)
			if name == "dsh" {
				path += ".zstd"
				z, e := zstd.NewWriter(nil)
				if e != nil {
					t.Fatal(e)
				}
				defer z.Close()
				data = z.EncodeAll(data, nil)
			}
			if e := os.WriteFile(path, data, 0600); e != nil {
				t.Fatal(e)
			}
			spec := api.Spec{Provider: name, Path: path}
			filtered, m, e := File(spec)
			if e != nil || m.Format != "visible-json" || bytes.Contains(filtered, []byte("secret")) {
				t.Fatal(m, e)
			}
			spec.Native = true
			native, m, e := File(spec)
			if e != nil || string(native) != raw || m.Version != api.Digest(native) {
				t.Fatal(m, e)
			}
		})
	}
}
