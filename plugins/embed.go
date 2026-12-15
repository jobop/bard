// Package plugins embeds the same prebuilt distribution used by npx.
package plugins

import _ "embed"

//go:embed bard-otel-0.1.0.tgz
var Bundle []byte
