## Contributing

[CI](https://github.com/jobop/bard/actions/workflows/ci.yml) runs on every push. It checks replica failover, MySQL outages, crashes during concurrent registration, archive recovery and topology isolation without model credentials.

Include the harness version, a minimal reproduction and the expected upstream set when reporting a discovery issue. Use synthetic records and keep credentials and private sessions out of reports. Run the checks relevant to your change from the repository root.

```sh
go vet ./...
go test -race ./...
(cd plugins && npm ci && npm test && npm run test:package)
bash samples/run.sh serial swarm
```

After installing plugin dependencies, run `bash scripts/regression-test.sh` to check quota races, causal order, crash recovery and 11 collaboration scenarios with local processes and synthetic events. No model service is required. With [MySQL test prerequisites](docs/04-cluster.md), add `--mysql` to cover both default and compacting clusters.

See the [test matrix](docs/testing.md) for multi-trace isolation, live model workflows, chaos tests and load tests.

Keep the single-page [English](book/en/README.md) and [Chinese](book/zh/README.md) papers in sync. [GitBook Git Sync](.gitbook.yaml) reads the book from `book/` on `main`. The [PDF and HTML editions](docs/editions) are versioned snapshots.

### Publishing a release

Push a new tag such as `v1.2.3` on the commit to ship. The [release workflow](.github/workflows/release.yml) tests Go and the plugins, then publishes six Linux, macOS and Windows archives with server.yaml, bundled plugins and Skill, SHA-256 checksums and generated release notes. Tags such as `v1.2.3-rc.1` create a prerelease and leave the latest stable release unchanged.

The same tag triggers [SDK publishing](sdk/RELEASING.md). For example, `v1.2.3` publishes `@jobop/bard-sdk@1.2.3` and `bard-session-sdk==1.2.3`. Each registry skips versions already published.

To build locally without publishing, run `bash scripts/release.sh v1.2.3 dist` on Linux with an empty output directory.
