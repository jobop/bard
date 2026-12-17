package daemon

import "github.com/jobop/bard/internal/api"

func upstream(g api.Graph, q api.Query, node string) (api.Graph, error) {
	return api.SelectUpstream(g, q, node, nil)
}
