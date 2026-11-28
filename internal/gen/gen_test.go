package gen

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/parkerbroadnax/idgraph/internal/hashing"
	"github.com/parkerbroadnax/idgraph/internal/ident"
)

var update = flag.Bool("update", false, "rewrite golden files")

func testHasher(t testing.TB) *hashing.Hasher {
	t.Helper()
	h, err := hashing.New([]byte("test-salt-0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func collect(t *testing.T, cfg Config) []Household {
	t.Helper()
	var out []Household
	if err := Generate(cfg, testHasher(t), func(hh Household) error {
		out = append(out, hh)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

func jsonl(t *testing.T, cfg Config) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := WriteJSONL(&buf, cfg, testHasher(t)); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestGolden pins the wire format and the full generation pipeline
// (PRNG, normalization, hashing, JSON). Run `go test ./internal/gen -update`
// after an intentional change, and review the diff.
func TestGolden(t *testing.T) {
	got := jsonl(t, Config{Households: 8, Seed: 42, SharedIPRate: 0.25, SharedIPPool: 2})
	path := filepath.Join("testdata", "households_n8_seed42.golden.jsonl")
	if *update {
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("output differs from %s; run with -update if intentional\n got:\n%s", path, got)
	}
}

func TestDeterministic(t *testing.T) {
	cfg := Config{Households: 200, Seed: 7, SharedIPRate: 0.1}
	if !bytes.Equal(jsonl(t, cfg), jsonl(t, cfg)) {
		t.Fatal("same seed produced different output")
	}
	cfg2 := cfg
	cfg2.Seed = 8
	if bytes.Equal(jsonl(t, cfg), jsonl(t, cfg2)) {
		t.Fatal("different seeds produced identical output")
	}
}

var hex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestHouseholdShape(t *testing.T) {
	hhs := collect(t, Config{Households: 2000, Seed: 1, SharedIPRate: 0.05})
	if len(hhs) != 2000 {
		t.Fatalf("got %d households, want 2000", len(hhs))
	}
	seenSize := map[int]bool{}
	for _, hh := range hhs {
		n := len(hh.Identifiers)
		seenSize[n] = true
		if n < MinIdentifiers || n > MaxIdentifiers {
			t.Fatalf("%s has %d identifiers", hh.HouseholdID, n)
		}
		ips := 0
		for _, id := range hh.Identifiers {
			if !id.Type.Valid() {
				t.Fatalf("%s: invalid type %q", hh.HouseholdID, id.Type)
			}
			if !hex64.MatchString(id.Value) {
				t.Fatalf("%s: value %q is not 64 hex chars", hh.HouseholdID, id.Value)
			}
			if id.Type == ident.IP {
				ips++
			}
		}
		if ips != 1 {
			t.Fatalf("%s has %d IPs, want 1", hh.HouseholdID, ips)
		}
		if len(hh.Segments) > MaxSegments {
			t.Fatalf("%s has %d segments", hh.HouseholdID, len(hh.Segments))
		}
		names := map[string]bool{}
		for _, s := range hh.Segments {
			if names[s.Name] {
				t.Fatalf("%s: duplicate segment %s", hh.HouseholdID, s.Name)
			}
			names[s.Name] = true
		}
	}
	for n := MinIdentifiers; n <= MaxIdentifiers; n++ {
		if !seenSize[n] {
			t.Errorf("no household with %d identifiers in 2000 samples", n)
		}
	}
}

// TestNoRawIdentifiersInOutput is the privacy guardrail: nothing that looks
// like a raw email, IP, or UUID may appear in emitted bytes.
func TestNoRawIdentifiersInOutput(t *testing.T) {
	out := string(jsonl(t, Config{Households: 500, Seed: 3, SharedIPRate: 0.2}))
	for _, bad := range []*regexp.Regexp{
		regexp.MustCompile(`@`),
		regexp.MustCompile(`example\.com`),
		regexp.MustCompile(`\b\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}\b`),
		regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-`),
	} {
		if loc := bad.FindStringIndex(out); loc != nil {
			t.Fatalf("raw identifier pattern %s found: %q", bad, out[max(0, loc[0]-20):loc[1]])
		}
	}
}

func ipHashes(hhs []Household) map[string]int {
	counts := map[string]int{}
	for _, hh := range hhs {
		for _, id := range hh.Identifiers {
			if id.Type == ident.IP {
				counts[id.Value]++
			}
		}
	}
	return counts
}

func TestSharedIPRate(t *testing.T) {
	t.Run("zero means all unique", func(t *testing.T) {
		counts := ipHashes(collect(t, Config{Households: 1000, Seed: 1, SharedIPRate: 0}))
		if len(counts) != 1000 {
			t.Fatalf("got %d distinct IPs, want 1000", len(counts))
		}
	})
	t.Run("one means all from pool", func(t *testing.T) {
		counts := ipHashes(collect(t, Config{Households: 1000, Seed: 1, SharedIPRate: 1, SharedIPPool: 5}))
		if len(counts) > 5 {
			t.Fatalf("got %d distinct IPs, want <= 5", len(counts))
		}
	})
}

func TestConfigValidation(t *testing.T) {
	h := testHasher(t)
	noop := func(Household) error { return nil }
	for _, cfg := range []Config{
		{Households: 0},
		{Households: MaxHouseholds + 1},
		{Households: 10, SharedIPRate: -0.1},
		{Households: 10, SharedIPRate: 1.1},
		{Households: 10, SharedIPPool: -1},
	} {
		if err := Generate(cfg, h, noop); err == nil {
			t.Errorf("Generate(%+v) succeeded, want error", cfg)
		}
	}
	if err := Generate(Config{Households: 1}, nil, noop); err == nil {
		t.Error("Generate with nil Hasher succeeded")
	}
}

func TestEmitErrorStops(t *testing.T) {
	stop := errors.New("stop")
	calls := 0
	err := Generate(Config{Households: 100}, testHasher(t), func(Household) error {
		calls++
		if calls == 3 {
			return stop
		}
		return nil
	})
	if !errors.Is(err, stop) || calls != 3 {
		t.Fatalf("err = %v, calls = %d; want stop after 3", err, calls)
	}
}

func TestJSONLRoundTrip(t *testing.T) {
	out := jsonl(t, Config{Households: 50, Seed: 9})
	sc := bufio.NewScanner(bytes.NewReader(out))
	lines := 0
	for sc.Scan() {
		var hh Household
		dec := json.NewDecoder(strings.NewReader(sc.Text()))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&hh); err != nil {
			t.Fatalf("line %d: %v", lines+1, err)
		}
		lines++
	}
	if lines != 50 {
		t.Fatalf("got %d lines, want 50", lines)
	}
}

func TestIPRangesDisjoint(t *testing.T) {
	for i := range 1000 {
		if strings.HasPrefix(uniqueIP(i), "100.") || !strings.HasPrefix(sharedIP(i), "100.") {
			t.Fatalf("ranges overlap at %d: %s %s", i, uniqueIP(i), sharedIP(i))
		}
	}
}

func BenchmarkGenerate(b *testing.B) {
	h := testHasher(b)
	cfg := Config{Households: 1000, Seed: 1, SharedIPRate: 0.05}
	b.ReportAllocs()
	for b.Loop() {
		if err := Generate(cfg, h, func(Household) error { return nil }); err != nil {
			b.Fatal(err)
		}
	}
}
