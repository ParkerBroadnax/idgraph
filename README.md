# idgraph: identity-graph segment matcher (Go)

A personal, work-in-progress learning project that uses **synthetic data
only**. It's a small model of identity resolution for ad serving: link a
household's identifiers (hashed email, CTV device ID, mobile ad ID, IP) with
a union-find graph, look up the household's audience segments, and apply
frequency caps within a latency budget. It does not reflect any company's
production architecture.

See [`docs/OUTLINE.md`](docs/OUTLINE.md) for the full plan.

## Status

| Milestone | State |
| --- | --- |
| 1. Skeleton and CI | done |
| 2. Synthetic data and hashing | done |
| 3. Identity graph (union-find) | next |
| 4–9. API, freq cap, metrics, C++ core, write-up | planned |

## Quick start

```sh
make ci     # vet + golangci-lint + race tests + gofmt check
make gen    # writes data/households.jsonl (10k households, dev salt)
make bench

# or directly:
IDGRAPH_SALT='at-least-16-bytes-of-secret' go run ./cmd/gen -n 100000 -seed 1 -out data/h.jsonl
```

One output line (wrapped here):

```json
{"household_id":"hh-0000000",
 "identifiers":[{"type":"ip","value":"2c9f8c6a…"},{"type":"maid","value":"d0bf5ef6…"}],
 "segments":[{"name":"cord_cutters","source":"1P"},{"name":"new_movers","source":"3P"}]}
```

`household_id` is ground truth for measuring how well the graph rebuilds
households later. A real ingest pipeline would never receive it.

## Layout

```
cmd/gen/            CLI: synthetic households → JSONL
internal/ident/     identifier types + normalization
internal/hashing/   HMAC-SHA256 keyed by salt
internal/gen/       deterministic generator (+ golden fixture in testdata/)
docs/OUTLINE.md     project plan
```

## Design notes

**HMAC-SHA256, not `sha256(salt + value)`.** Both are "salted SHA-256."
HMAC is the standard keyed construction: it has a security proof, it is not
exposed to length-extension attacks, and it avoids concatenation ambiguity.
The salt works as a secret key. It must match between ingest and bid time,
and it stops dictionary attacks on low-entropy inputs such as emails and
IPv4 addresses, of which there are only about 4 billion.

**Domain separation.** The hash input is `type || 0x00 || normalized_value`.
The same string used as a CTV ID and as a MAID hashes to unrelated values, so
different kinds of identifier can't collide.

**Normalize before hashing.** `Alice@Example.com ` and `alice@example.com`
must produce the same hash, or match rate drops for no reason. IPs are
parsed and re-printed in canonical form with `net/netip`.

**Salt from an env var only, with no default.** A flag would leak into shell
history and `ps`. Without a default, a placeholder secret can't ship by
accident. `hashing.New` rejects salts shorter than 16 bytes.

**Shared IPs as deliberate noise.** Every household has one IP, and a
configurable fraction draw theirs from a small pool in `100.64.0.0/10`, the
carrier-grade NAT range, where unrelated households share an address. Unique
IPs come from `10.0.0.0/8`, so the two ranges never overlap. Milestone 3 has
to handle the resulting false-merge risk (for example, never union on IP
alone, or cap the degree of an IP node).

**Deterministic and streaming.** A seeded PCG PRNG gives byte-identical
output for the same seed and salt. That's what makes the golden test
possible. Households are emitted through a callback and written with a
buffered JSON encoder, so memory stays flat at 1M households.

**JSONL.** One record per line streams, appends, splits for parallel ingest,
and works with `jq` and `head`.

**`internal/` packages.** The packages can't be imported from outside the
module, so their APIs can change freely while the design settles.

**Privacy test.** `TestNoRawIdentifiersInOutput` scans generated output for
anything that looks like an email, IPv4 address, or UUID, so a regression
that leaks raw identifiers fails CI.

**CI.** gofmt, a `go mod tidy` drift check, `go vet`, golangci-lint v2
(standard set plus gosec, errorlint, revive, gocritic), then
`go test -race -shuffle=on`, then a generator smoke run. `-shuffle` catches
tests that depend on running in a particular order.

## Measured so far

On a 2-vCPU cloud Linux VM, Go 1.24, with `go test -bench . -benchmem`:

| Benchmark | Result |
| --- | --- |
| `BenchmarkHash` (one email) | ~770 ns/op, 11 allocs/op |
| `BenchmarkGenerate` (1k households) | ~3.6 ms/op |

Hashing happens at ingest time, not on the bid path, so it isn't
latency-critical yet. If bid-time hashing is ever needed, a pooled or
reused `hmac` state would remove most of those allocations.
