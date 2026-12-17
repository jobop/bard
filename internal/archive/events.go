package archive

import (
	"net/http"
	"strconv"

	"github.com/jobop/bard/internal/api"
)

// A direct SDK sends one event, never the accumulated session. Commit the
// reconstructed snapshot with the same conditional write used by PUT.
func (s Service) appendSDK(w http.ResponseWriter, r *http.Request, n, id string, m api.Meta, data []byte) {
	limit, err := strconv.Atoi(r.Header.Get("Bard-Max-Bytes"))
	if err != nil || limit < 1 || limit > api.MaxFile || m.Format != "session-json" || m.Size != len(data) || m.Version != api.Digest(data) || m.Revision < 1 || m.Revision > int64(limit) {
		http.Error(w, "invalid SDK event", 400)
		return
	}
	var prefix []byte
	var revision int64
	if m.Revision > 1 {
		prefix, revision, err = s.EventPrefix(r.Context(), n, id)
		if err != nil {
			writeFailure(w, err)
			return
		}
	}
	body, err := api.AppendEvent(m, data, prefix, revision)
	if err != nil {
		http.Error(w, err.Error(), 409)
		return
	}
	if len(body) > limit {
		http.Error(w, "event log exceeds upload limit", 413)
		return
	}
	m.Version, m.Count, m.Size = api.Digest(body), int(m.Revision), len(body)
	receipt, err := s.Save(r.Context(), n, id, m, body)
	if err != nil {
		writeFailure(w, err)
		return
	}
	api.Reply(w, struct {
		api.StoreReceipt
		Size int `json:"size"`
	}{receipt, m.Size})
}
