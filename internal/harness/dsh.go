package harness

import (
	"encoding/json"
	"io"
	"path/filepath"
	"strings"

	"github.com/klauspost/compress/zstd"
)

func init() {
	register("dsh", Adapter{
		Format: "native-jsonl", Parse: dsh, Native: nativeLines,
		Patch: profile,
		Store: DirectoryStore{Candidates: func(path string) []string { return []string{filepath.Base(filepath.Dir(path))} }, Verify: sessionHeader, Decode: decodeDSH, Match: func(path, id string) bool {
			name := filepath.Base(path)
			return filepath.Base(filepath.Dir(path)) == id && strings.HasPrefix(name, "session.") && (strings.HasSuffix(name, ".jsonl.zstd") || strings.HasSuffix(name, ".jsonl"))
		}},
	})
}

func decodeDSH(path string, r io.Reader) (io.ReadCloser, error) {
	if !strings.HasSuffix(path, ".zstd") {
		return io.NopCloser(r), nil
	}
	z, err := zstd.NewReader(r, zstd.WithDecoderMaxMemory(MaxFile), zstd.WithDecoderConcurrency(1))
	if err != nil {
		return nil, err
	}
	return z.IOReadCloser(), nil
}

func dsh(raw []byte, add emit) error {
	return lines(raw, func(row []byte) error {
		var event struct {
			Type string
			Data json.RawMessage
		}
		if e := json.Unmarshal(row, &event); e != nil {
			return e
		}
		switch event.Type {
		case "tool/result":
			// Only include the model-facing result, never tool arguments or presentation metadata.
			var result struct {
				Message message
				Content json.RawMessage
				Text    string
			}
			if json.Unmarshal(event.Data, &result) != nil {
				return nil
			}
			m := result.Message
			m.Role = "tool"
			if len(m.Content) == 0 {
				m.Content = result.Content
			}
			if len(m.Content) == 0 && result.Text != "" {
				add("tool", result.Text)
			} else {
				m.write(add)
			}
		case "agent/inbox/spliced":
			var inbox struct {
				Inserted []struct {
					Source  struct{ Kind string }
					Content json.RawMessage
				}
			}
			if json.Unmarshal(event.Data, &inbox) == nil {
				for _, item := range inbox.Inserted {
					if item.Source.Kind == "user" {
						(message{Role: "inbox-user", Content: item.Content}).write(add)
					}
				}
			}
		case "user/message":
			var m message
			if e := json.Unmarshal(event.Data, &m); e != nil {
				return e
			}
			m.Role = "user"
			m.write(add)
		case "assistant/message":
			var data struct{ Message message }
			if e := json.Unmarshal(event.Data, &data); e != nil {
				return e
			}
			data.Message.Role = "assistant"
			data.Message.write(add)
		}
		return nil
	})
}
