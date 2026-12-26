# Bard release compatibility review

The source is the Git history of [jobop/bard](https://github.com/jobop/bard). These four reviews compare successive tags within two distinct parts of that history. They cover six commits across four disjoint ranges. The two shared endpoints are baselines for the next comparison. This review skips releases between v0.1.6 and v0.1.10. Apply the advice only to its stated version pair, especially for authentication and MySQL configuration.

## Revision pins

| Tag | Commit |
| --- | --- |
| [v0.1.4](https://github.com/jobop/bard/tree/v0.1.4) | `9b80fbcb9b5c6f5b9d131c16e0f072b58270c546` |
| [v0.1.5](https://github.com/jobop/bard/tree/v0.1.5) | `154a8c3244a674f9d30ddcb04d2dbfbd04a85391` |
| [v0.1.6](https://github.com/jobop/bard/tree/v0.1.6) | `34d281ea16e3b34b74a9729d8032dd8b0e99812d` |
| [v0.1.10](https://github.com/jobop/bard/tree/v0.1.10) | `998568f1604ce8556f9f86819d65e04c9da4ca16` |
| [v0.1.11](https://github.com/jobop/bard/tree/v0.1.11) | `3d6487df9f8c127acd831871522b62ffb72f8187` |
| [v0.1.12](https://github.com/jobop/bard/tree/v0.1.12) | `a8311a9e1d86018367cc59104eea5db43ffc9d7d` |

## Evidence and scope

| Comparison | Primary references | Decision |
| --- | --- | --- |
| [v0.1.4 to v0.1.5](https://github.com/jobop/bard/compare/v0.1.4...v0.1.5) | [Migration instructions](https://github.com/jobop/bard/blob/v0.1.5/docs/reference.md#direct-sdk), [publication checks](https://github.com/jobop/bard/blob/v0.1.5/internal/server/sdk_direct.go), [offline queue](https://github.com/jobop/bard/blob/v0.1.5/internal/archive/index_queue.go) | Coordinate the protocol change, keep active Store locations stable and wait for committed receipts. |
| [v0.1.5 to v0.1.6](https://github.com/jobop/bard/compare/v0.1.5...v0.1.6) | [Authentication selection](https://github.com/jobop/bard/blob/v0.1.6/internal/api/api.go), [gateway tests](https://github.com/jobop/bard/blob/v0.1.6/internal/daemon/storage_test.go), [Redis tests](https://github.com/jobop/bard/blob/v0.1.6/scripts/store/redis_lock.py) | Audit listener reachability, verify origin format and exercise Redis expiry and recovery. |
| [v0.1.10 to v0.1.11](https://github.com/jobop/bard/compare/v0.1.10...v0.1.11) | [Service defaults](https://github.com/jobop/bard/blob/v0.1.11/cmd/bard/components.go), [publication defaults](https://github.com/jobop/bard/blob/v0.1.11/cmd/bard/memory.go), [SDK changes](https://github.com/jobop/bard/blob/v0.1.11/sdk/CHANGELOG.md) | Remove obsolete options, prevent unintended publication and set durable publisher identities explicitly. |
| [v0.1.11 to v0.1.12](https://github.com/jobop/bard/compare/v0.1.11...v0.1.12) | [Python SDK](https://github.com/jobop/bard/blob/v0.1.12/sdk/python/bard_sdk.py), [TypeScript SDK](https://github.com/jobop/bard/blob/v0.1.12/sdk/typescript/index.ts), [plugin manager](https://github.com/jobop/bard/blob/v0.1.12/internal/onboard/manager.go) | Set error handling deliberately, synchronize local binaries and plan plugin ownership and rollback. |

The review used local `git log`, `git diff` and `git show` on the tagged trees. Each record names relevant source files or tests in its target version. The records and both handoffs are original role-based analyses of those changes. Deployment scenarios and acceptance recommendations illustrate operational decisions. No production environment was observed. The links identify upstream sources. The local tags supplied the evidence without a network lookup.

## Reproduction

Use a local clone with the pinned tags. Run these commands from the directory containing this review, substituting the repository path.

```sh
python3 -B verify_sources.py /path/to/bard
python3 -B verify_sources.py /path/to/bard --sdk-tests
```

The first command verifies all six tag targets, ancestry, non-overlapping commit ranges, 112 source signatures and two removals. With `cases.json` present it checks the record count, word bounds and file references. Literal source checks support inspection of the claims. They cannot establish runtime compatibility alone.

The optional command copies SDK files from the pinned trees to a temporary directory and runs offline tests. With Python 3.12.14 and Node.js 24.22.3, `scripts/sdk-simplified-test.mjs` passed at v0.1.11 and v0.1.12. The v0.1.12 `scripts/sdk-scope-test.py` also passed. These checks exercise retry, trace changes, error handling and concurrent revision generation. Go, bridge-process, plugin installation, Redis, MySQL, S3 and live deployment tests were reviewed only where cited. They were not executed. No model calls, credentials or service traffic were needed.
