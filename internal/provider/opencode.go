package provider

import "encoding/json"

func opencode(raw []byte, add emit) error {
	var export struct {
		Messages []struct {
			Info  struct{ Role string }
			Parts []block
		}
	}
	if e := json.Unmarshal(raw, &export); e != nil {
		return e
	}
	for _, m := range export.Messages {
		writeParts(m.Info.Role, m.Parts, add)
	}
	return nil
}
