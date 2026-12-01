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
| 3. Identity graph (union-find) | done |
| 4. Segment lookup endpoint | next |
| 5–9. Freq cap, metrics, C++ core, write-up | planned |

## Quick start

```sh
make ci     # vet + golangci-lint + race tests + gofmt check
make gen    # writes data/households.jsonl (10k households, dev salt)
make ingest # builds the graph from it and scores it against ground truth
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
internal/graph/     union-find identity graph, JSONL ingest, accuracy evaluator
cmd/ingest/         CLI: JSONL → graph → stats + accuracy report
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
IPs come from `10.0.0.0/8`, so the two ranges never overlap. The identity
graph handles the resulting false-merge risk with an IP degree cap (below).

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

### Identity graph (Milestone 3)

**Why union-find.** "These identifiers were seen together" is an
equivalence relation, and the question at bid time is "which equivalence
class is this identifier in?" Union-find answers that in amortized
near-constant time (O(α(n)), where α ≤ 4 for any realistic n) with 8 bytes
per node. A graph database could also answer arbitrary path queries, but
the bid path only needs class membership, and it needs it in microseconds.
Union by size plus path halving gives the α(n) bound. Path halving is the
iterative, one-pass form of path compression.

**Flat int32 arrays, not pointers.** Each identifier gets a dense `int32`
node ID, and the forest is two `[]int32` slices. That's cache-friendly,
the GC has nothing to scan, and it maps directly to the C++ port planned
for Milestone 7.

**Strong vs. weak identifiers.** Emails, CTV IDs, and MAIDs are unioned as
soon as they appear in the same record. IPs aren't, because a union can't be
undone, and one CGNAT address would chain thousands of unrelated
households into a single cluster. Instead, each IP's degree is measured:
how many distinct households (on the strong-only graph) it was seen with,
counting each IP-only observation as its own anonymous household. IPs with
degree ≤ `MaxIPDegree` are trusted and unioned. Above that, the IP is
marked shared, and a lookup returns `Shared` instead of a guess. This
**favors precision over recall**: a false match sends the wrong ads and
breaks frequency caps, which costs more than a missed match.

**Measure every degree before applying any IP union.** If IP unions were
applied one at a time, a trusted IP could merge two households and change
the degree measured for the next IP. The result would then depend on Go's
randomized map iteration order. Measuring first makes the result
order-independent (`TestLinking/degree_measured_before_ip_unions`).

**Build, then freeze.** `find` writes to the forest (path halving), so a
union-find isn't safe for concurrent reads. `Builder.Build` resolves every
node once into a flat `[]ClusterID`. The resulting `Graph` is immutable:
a lookup is one hex decode, one map read, and one slice index, with no
locks. `TestConcurrentLookups` runs under `-race` to keep it that way. To
update, you build a new graph offline and swap the pointer. Freq-cap state,
which changes on every request, is the part that needs real concurrency
control (Milestone 5).

**`[32]byte` map keys, not hex strings.** Half the key bytes, and no
pointers in the map, so the GC skips it entirely. The identifier type isn't
part of the key, because hashing is already domain-separated by type.

**Branch-free hex decoding.** Profiling `BenchmarkLookup` showed the first
version of `ParseDigest`, a switch per character, using about half the
lookup time. A 256-entry table with one validity check at the end cut
lookup at 10k households from ~550–615 ns to ~160–190 ns. Notably, the
`ParseDigest` microbenchmark barely changed: it decodes the same string
every iteration, so the branch predictor is always right. Real lookups see
varied digests, and that's where mispredictions cost time. A
microbenchmark can hide the effect it's meant to measure.

**Deterministic cluster IDs.** Clusters are numbered by their lowest node
ID, which follows input order. The same input always gives the same IDs,
whatever the union or map order, so the golden file is stable.

**Ground-truth evaluation.** `Evaluator` uses the generator's
`household_id` (which the graph never reads) to count *exact*, *falsely
merged*, *split*, and *unresolved* households. This is how the cap gets
tuned, and it's how real identity graphs are scored against a labeled truth
set. The golden fixture (`internal/graph/testdata/`) uses readable fake
digests (`e1e1…` = email 1, `f1f1…` = shared IP) and shows the tradeoff at
caps 0, 1, 2, and 100.

**Honest caveat about the cap.** The generator emits each household as one
complete record, so there are never split observations for a higher cap to
fix. On this data, cap 1 is optimal by construction. Real data has a
household's TV and phone show up in separate records, linked only by home
IP, so the cap becomes a genuine precision/recall dial. The fixture's
`hh-F` shows that case, where cap 2 fixes a split. Simulating split
observations in the generator would be a useful extension.

## Measured so far

On a 2-vCPU cloud Linux VM, Go 1.24, with `go test -bench . -benchmem`:

| Benchmark | Result |
| --- | --- |
| `BenchmarkHash` (one email) | ~770 ns/op, 11 allocs/op |
| `BenchmarkGenerate` (1k households) | ~3.6 ms/op |

Identity graph, Intel i7-1065G7 laptop (8 threads) under WSL2, Go 1.25,
`go test -bench . -benchmem -count 3` (ranges across the 3 runs):

| Benchmark | Result |
| --- | --- |
| `BenchmarkLookup` (10k households, ~30k ids) | 158–189 ns/op, 0 allocs |
| `BenchmarkLookup` (100k households, ~300k ids) | 415–457 ns/op, 0 allocs |
| `BenchmarkBuild` (100k households, in memory) | 0.40–0.43 s/op, 88 MB/op |

The step from 10k to 100k is most likely cache misses once the index no
longer fits in cache. That's a hypothesis I haven't verified with hardware
counters.

`cmd/ingest` on 1M generated households (seed 1, 5% on shared IPs;
~2.97M identifiers), one run per cap:

| `-max-ip-degree` | exact | falsely merged | unresolved | largest cluster |
| --- | --- | --- | --- | --- |
| 0 (ignore IPs) | 79.96% | 0 | 20.04% | 4 ids |
| **1 (default)** | **99.08%** | **0** | 0.92% | 5 ids |
| 2 | 98.26% | 1.03% | 0.71% | 9 ids |
| unlimited (naive) | 95.44% | 4.56% | 0 | 34 ids |

There were no splits at any cap, which is expected given the caveat above.
Build time was ~14.4–14.9 s per run. That includes streaming and
JSON-decoding the 1M-line file, which I haven't profiled separately; the
in-memory `BenchmarkBuild` is the cleaner number. Graph heap after build
was ~175 MiB (~62 B per identifier, map included).

Hashing happens at ingest time, not on the bid path, so it isn't
latency-critical yet. If bid-time hashing is ever needed, a pooled or
reused `hmac` state would remove most of those allocations.
