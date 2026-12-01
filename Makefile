# Dev-only salt so `make gen` works locally. Real runs set IDGRAPH_SALT themselves.
DEV_SALT ?= dev-only-salt-change-me-0123456789

.PHONY: all fmt vet lint test bench gen ingest golden ci

all: ci

fmt:
	gofmt -w .

vet:
	go vet ./...

lint:
	golangci-lint run

test:
	go test -race -count=1 ./...

bench:
	go test -run=^$$ -bench=. -benchmem ./...

golden:
	go test ./internal/gen ./internal/graph -run TestGolden -update

gen:
	@mkdir -p data
	IDGRAPH_SALT=$(DEV_SALT) go run ./cmd/gen -n 10000 -seed 1 -out data/households.jsonl
	@wc -l data/households.jsonl

ingest: gen
	go run ./cmd/ingest -in data/households.jsonl

ci: vet lint test
	@test -z "$$(gofmt -l .)" || (echo "gofmt needed:"; gofmt -l .; exit 1)
