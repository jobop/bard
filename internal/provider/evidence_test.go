package provider

import (
	"strings"
	"testing"

	"github.com/jobop/bard/internal/api"
)

func TestEvidenceProjection(t *testing.T) {
	for h, raw := range map[string]string{
		"dsh": `{"type":"agent/inbox/spliced","data":{"inserted":[{"source":{"kind":"user"},"content":"question"}]}}
{"type":"tool/result","data":{"content":[{"type":"text","text":"evidence-42"},{"type":"thinking","text":"hidden"}],"args":"hidden"}}
`,
		"opencode": `{"messages":[{"info":{"role":"user"},"parts":[{"type":"text","text":"question"}]},{"info":{"role":"assistant"},"parts":[{"type":"tool","state":{"status":"completed","output":"evidence-42","input":"hidden"}},{"type":"tool","state":{"status":"running","output":"hidden"}}]}]}`,
		"pi": `{"type":"message","id":"a","message":{"role":"user","content":"question"}}
{"type":"message","id":"b","parentId":"a","message":{"role":"toolResult","content":"hidden"}}
{"type":"message","id":"c","parentId":"a","message":{"role":"toolResult","content":[{"type":"text","text":"evidence-42"},{"type":"image","data":"hidden"}],"details":"hidden"}}
`,
	} {
		t.Run(h, func(t *testing.T) {
			s := api.Spec{Provider: h, Mode: "evidence"}
			data, m, err := encode(s, []byte(strings.TrimSpace(raw)))
			if err != nil || m.Format != "evidence-json" || !strings.Contains(string(data), "question") || !strings.Contains(string(data), "evidence-42") || strings.Contains(string(data), "hidden") {
				t.Fatalf("%s %v", data, err)
			}
			s.Mode = "visible"
			data, _, _ = encode(s, []byte(raw))
			if strings.Contains(string(data), "evidence-42") {
				t.Fatal("unexpected disclosure")
			}
		})
	}
}

func TestEvidenceDisclosurePolicy(t *testing.T) {
	raw := []byte(`{"type":"user/message","data":{"content":"question"}}
{"type":"tool/result","data":{"message":{"role":"tool","toolCallId":"test","content":[{"type":"text","text":"result from dsh"},{"type":"text","text":"Authorization: Bearer private-value"}]},"meta":{"value":"private-meta"}}}
`)
	for _, tc := range []struct {
		mode          string
		tool, private bool
	}{
		{"", false, false}, {"visible", false, false}, {"evidence", true, false}, {"native", true, true},
	} {
		data, _, err := encode(api.Spec{Provider: "dsh", Mode: tc.mode}, raw)
		if err != nil || strings.Contains(string(data), "result from dsh") != tc.tool || strings.Contains(string(data), "private-") != tc.private {
			t.Fatal(tc.mode, string(data), err)
		}
	}
	for _, mode := range []string{"unknown", "evidence", "visible"} {
		if _, _, e := encode(api.Spec{Mode: mode, Native: true, Provider: "dsh"}, raw); e == nil {
			t.Fatal("accepted", mode)
		}
	}
	for _, line := range []string{"API_KEY=example", `{"password":"example"}`, "-----BEGIN PRIVATE KEY-----\nexample", "https://user:example@host/", "prefix " + strings.Repeat("x", 4087) + " Authorization: Bearer example"} {
		if filterEvidence(line) != "[redacted]" {
			t.Fatal("expected block redaction")
		}
	}
}
