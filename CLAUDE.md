# CLAUDE.md

Context for Claude Code working in this repo.

## What this is
A personal learning project: a Go service that resolves hashed identifiers
to households through a union-find identity graph, returns audience
segments, and applies frequency caps. It uses synthetic data only. The full
plan and milestones are in `docs/OUTLINE.md`; read it before starting a
milestone.

Owner: Parker Broadnax. Built for interview demos for the FreeWheel
Buyercloud Ad Serving role. Parker wants design choices explained so he can
talk about them in interviews. When you make a non-obvious choice, explain it
in a code comment or in the "Design notes" section of `README.md`.

## Status
- [x] Milestone 1: skeleton, go.mod, CI
- [x] Milestone 2: synthetic generator and salted hashing (HMAC-SHA256)
- [x] Milestone 3: identity graph (union-find, IP degree cap, ingest, evaluator)
- [ ] Milestone 4: segment lookup endpoint, next
- [ ] Milestones 5–9: see `docs/OUTLINE.md`

## Layout
- `cmd/gen`: CLI that writes hashed households as JSONL
- `cmd/ingest`: CLI that builds the graph from JSONL and scores accuracy
- `internal/ident`: identifier types and normalization
- `internal/hashing`: HMAC-SHA256 hasher (the salt is the key)
- `internal/gen`: deterministic synthetic household generator
- `internal/graph`: union-find identity graph; Builder → immutable Graph
- New packages from the outline (`segments`, `freqcap`, `api`, `metrics`)
  go under `internal/`.

## Commands
- `make ci`: vet, golangci-lint, race tests, gofmt check (what CI runs)
- `make test`, `make lint`, `make bench`
- `make gen`: writes `data/households.jsonl` (10k households, dev salt)
- `make ingest`: runs `make gen`, then builds and scores the graph
- `make golden`: regenerates golden files. Review the diff before
  committing it.

## Conventions
- Stdlib only unless a dependency clearly earns its place. Gin and protobuf
  come in at Milestone 4, matching the Senet project.
- Table-driven tests. Concurrency code needs a test that is meaningful
  under `-race`.
- Raw identifiers must never be written out. `TestNoRawIdentifiersInOutput`
  enforces this; keep it passing.
- The salt comes only from the `IDGRAPH_SALT` env var. There is no default
  and no command-line flag.
- Output must stay deterministic for a given seed and salt.
- Only report benchmark numbers that were actually measured. Don't describe
  this as FreeWheel's architecture.
