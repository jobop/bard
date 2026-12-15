# Business extensions

[Configuration](../../docs/reference.md#session-metadata-and-topology-plugins) · [中文配置](../../docs/reference.zh-CN.md#自定义-session-元数据与拓扑)

Use `set` and `filter` for simple rules. To implement a custom rule, add a Go file to this package, register a factory at initialization and rebuild Bard. This runs trusted code in process. No scripts or modules are loaded from configuration.

| Config key | Stage | Input |
| --- | --- | --- |
| `reportPlugins` | `report` | Local report identity and mutable metadata, before registration and publication |
| `topologyFilters` | `server` | Requester's redacted view after causal discovery |
| `topologyPostprocessors` | `daemon` | Downloaded view before the cache swap |

Use `RegisterRowProcessor` for deterministic annotations and filters that depend only on the current session and configuration. The daemon invokes these processors on changed rows independently. A processor that inspects other sessions or edits calls must use `RegisterProcessor`, which keeps the whole-view protocol and its 128 MiB limit on the daemon. Server processors still receive the authorized view.

For example, copy the publishing node into each report and let readers display its project in the description.

```go
package extension

import (
    "encoding/json"

    "github.com/jobop/bard/internal/api"
)

func init() {
    RegisterReporter("origin", func(raw json.RawMessage) (Reporter, error) {
        var opt struct{ Key string }
        if err := decode(raw, &opt); err != nil {
            return nil, err
        }
        return func(c Context, _ Report, fields api.Metadata) error {
            fields[opt.Key] = c.Node
            return nil
        }, nil
    })

    RegisterProcessor("prefix", func(raw json.RawMessage) (Processor, error) {
        if err := decode(raw, &struct{}{}); err != nil {
            return nil, err
        }
        return func(_ Context, v *View) error {
            for id, s := range v.Sessions {
                if p := s.Metadata["project"]; s.Readable && p != "" {
                    s.Description = "[" + p + "] " + s.Description
                    v.Sessions[id] = s
                }
            }
            return nil
        }, nil
    })
}
```

Enable these on a Daemon with the following fragment.

```json
{
  "reportPlugins": [{"name":"origin","options":{"key":"origin"}}],
  "topologyPostprocessors": [{"name":"prefix","options":{}}]
}
```

## Contract

- Factories parse configuration at startup. Callbacks must be deterministic, safe for concurrent use and free of blocking I/O. Never retain mutable inputs. The Server can return an unchanged revision without invoking plugins. Roll out identical implementations on every replica and change the policy version when behavior changes.
- Each processor receives an isolated view. Remove sessions or invocations, clear a caller, trim prior results or sources in order, or edit readable descriptions and metadata. Bard prunes dangling references after each step. New calls, invented dependencies, changed identities and permission edits fail validation. The original directory stays intact.
- Return an error for invalid input. A callback panic or invalid edit fails the operation. A failed refresh keeps the last good view marked stale. A failed report prevents registration or publication. Existing leases may expire.
- Use `go test -race ./...` for contract tests. The integration scripts `scripts/cluster-test.sh` and `scripts/automatic-test.sh` exercise the MySQL directory and archive recovery paths.
