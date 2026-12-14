package provider

import (
	"github.com/jobop/bard/internal/api"
	"github.com/klauspost/compress/zstd"
	"os"
	"testing"
)

func TestProviders(t *testing.T) {
	for name, raw := range map[string]string{
		"pi": `{"type":"message","id":"a","message":{"role":"user","content":"ok"}}
{"type":"message","id":"b","parentId":"a","message":{"role":"assistant","content":"sibling"}}
{"type":"message","id":"c","parentId":"a","message":{"role":"assistant","content":[{"type":"thinking","text":"secret"}]}}
{"partial":`,
		"opencode": `{"messages":[{"info":{"role":"user"},"parts":[{"type":"text","text":"ok"},{"type":"tool","text":"hidden"},{"type":"text","text":"synthetic","synthetic":true}]}]}`,
		"dsh": `{"type":"assistant/message","data":{"message":{"content":[{"type":"text","text":"ok"},{"type":"thinking","text":"secret"}]}}}
`,
	} {
		t.Run(name, func(t *testing.T) {
			path := t.TempDir() + "/data"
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
			rows, e := Load(api.Spec{Provider: name, Path: path})
			if e != nil || len(rows) != 1 || rows[0].Text != "ok" {
				t.Fatal(rows, e)
			}
		})
	}
}
