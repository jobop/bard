package provider

import "encoding/json"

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
