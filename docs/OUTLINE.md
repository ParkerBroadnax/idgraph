# Project Outline: Identity-Graph Segment Matcher (Go)

**Owner:** Parker Broadnax
**Status:** Work in progress, listed on resume and cover letter for the FreeWheel Software Engineer role (Buyercloud Ad Serving, Job ID R443399)
**Inspired by:** FreeWheel white paper *Expanding the Addressable Universe: Publisher First-Party Data* (2024)

## Context for a new chat

I'm applying to a Software Engineer role on FreeWheel's Buyercloud Ad Serving team (Comcast). Their ad server processes billions of auctions a day and runs bidding strategies in milliseconds. Their stack is Go, C++, Java, AWS, and Kubernetes.

FreeWheel's white paper describes how cookie loss and CTV fragmentation make *identity resolution* hard. Identity resolution means linking a person's or household's identifiers across devices so audience segments can still be targeted. This project is a small, honest, toy version of that problem, built for interview demos and to show I can work with Go performance and concurrency.

I already have a Go project (Senet: Gin HTTP server, protobuf/protojson API, GitHub Actions CI with gofmt, go vet, golangci-lint, race-enabled tests, golden-file tests, deployed on Fly.io). I want to reuse those patterns here.

## Goal

Build a Go service that takes a mock bid request with one or more identifiers, resolves them to a household through an identity graph, returns the matching audience segments, and applies a frequency cap. Lookup latency and match rate should be measured.

**Non-goals:** real personal data, a real bidder or auction, a production identity graph, ML.

## Core concepts (from the white paper, in engineering terms)

| Concept | What it means here |
| --- | --- |
| Identifier | Hashed email, CTV device ID, mobile ad ID (MAID), household IP |
| Identity graph | Union-find (disjoint set) linking identifiers that belong to the same household |
| Audience segment | A label attached to a household (e.g., `sports_fans`, `new_movers`) |
| 1P / 2P / 3P data | Segment source tag: first-party, second-party, third-party |
| Match rate | % of bid requests where at least one identifier resolves to a known household |
| Frequency cap | Max ad exposures per household per campaign per time window |
| Privacy-forward | Identifiers are SHA-256 hashed with a salt before ingest; no raw PI stored |

## Architecture

```
synthetic data generator ──► ingest (batch) ──► identity graph (union-find)
                                              └─► segment store (household → segments)

bid request (HTTP/protobuf) ──► resolver ──► segment lookup ──► frequency cap check ──► response
                                     │
                                     └─► metrics (match rate, latency histogram)
```

### Components
1. **`gen/`**: synthetic data generator. Creates N households, each with 1–5 identifiers (some shared IPs to simulate noise), plus segment assignments. Outputs JSONL or CSV.
2. **`graph/`**: union-find with path compression and union by rank. Maps hashed identifier → household root ID.
3. **`segments/`**: household ID → set of segments (with source tag 1P/2P/3P).
4. **`freqcap/`**: in-memory counter per (household, campaign) with a sliding or fixed time window. Must be safe under concurrent requests.
5. **`api/`**: protobuf-defined `MatchRequest` / `MatchResponse`, served over HTTP (Gin) using protojson, the same as in Senet.
6. **`metrics/`**: match-rate counter and latency histogram; expose at `/metrics` (Prometheus format is a plus).

### API sketch
```proto
message MatchRequest {
  repeated Identifier ids = 1;   // type + hashed value
  string campaign_id = 2;
}
message MatchResponse {
  bool matched = 1;
  string household_id = 2;
  repeated string segments = 3;
  bool frequency_capped = 4;
}
```

## Milestones

1. **Skeleton:** repo, go.mod, CI copied from Senet (gofmt, vet, golangci-lint, `go test -race`).
2. **Synthetic data + hashing:** generator, salted SHA-256 hashing utility, tests.
3. **Identity graph:** union-find + ingest; unit tests for linking/transitivity; golden-file test on a small fixture.
4. **Segment lookup endpoint:** protobuf API, `/match` handler, protojson golden tests.
5. **Frequency capping:** concurrent-safe counter; race tests with many goroutines.
6. **Measurement:** `testing.B` benchmarks for lookup (target: p99 well under 1 ms in-process), match-rate metric, `/metrics`.
7. **C++ resolver core (for FreeWheel's C++ roles):** reimplement the hot path (union-find with flat arrays, compact segment store, thread-safe frequency cap) in C++ as a small gRPC service behind the *same* protobuf contract. Run the existing golden tests against both implementations; benchmark Go vs. C++ on identical data. Tooling: CMake, GoogleTest, Google Benchmark, ThreadSanitizer + AddressSanitizer in CI, clang-format/clang-tidy. Avoid cgo. Only add C++ to the resume once this exists.
8. **Write-up:** README with design choices, benchmark results, and tradeoffs (memory vs. speed, sharding, sync.Map vs. mutex vs. striped locks, Go vs. C++).
9. **Stretch:** deploy to AWS with Terraform (closes the Terraform gap for the SRE Streaming HUB role) and/or Fly.io; run a load test (e.g., `vegeta` or `k6`); sharded freq-cap map; snapshot/reload of the graph; a "contextual fallback" when no identifier matches; a Dockerfile + a Kubernetes manifest.

## Testing plan
- Unit tests per package; table-driven.
- Race-enabled tests for freq-cap and concurrent lookups.
- Golden-file tests for API wire format (same pattern as Senet).
- Benchmarks: lookup by number of identifiers per request; graph size 10k / 100k / 1M households.

## Interview talking points this enables
- Why union-find: near-constant-time lookups; tradeoff vs. a full graph DB.
- Latency budget thinking: where time goes in a bid path and what to cache.
- Concurrency: lock contention on hot households; striped locks vs. sync.Map.
- Privacy: hashing/salting identifiers; ties to my AES-256-GCM field-level encryption work at CrestArc and to clean rooms in the white paper.
- CTV signal loss: IP addresses are unreliable, so the graph tolerates noisy shared IPs.
- Cost: memory footprint per household and how I'd shard across pods.

## Questions to ask FreeWheel (from this project)
- How does the bidder handle requests with weak or missing identity signals? Is there a contextual fallback?
- Where does identity resolution happen relative to the bid: precomputed segments vs. lookup at bid time?
- How is frequency capping kept consistent across many ad-server instances?

## Honesty guardrails
- Describe it as a personal, work-in-progress learning project using synthetic data only.
- Don't claim it reflects FreeWheel's actual architecture.
- Only quote benchmark numbers I've actually measured.

## Prompt to start the next chat
> I'm building the project in the attached outline: a Go identity-graph segment matcher. Start with Milestone 1 and 2: set up the repo structure, go.mod, a GitHub Actions CI workflow (gofmt, go vet, golangci-lint, race-enabled tests), and a synthetic data generator with salted SHA-256 hashing. Explain your design choices as you go so I can talk about them in interviews.
