// Package plugins embeds the offline Daemon plugin distribution.
package plugins

import _ "embed"

//go:embed bard-otel-0.1.0.tgz
var Bundle []byte
