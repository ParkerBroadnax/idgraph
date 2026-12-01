package graph

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/parkerbroadnax/idgraph/internal/gen"
	"github.com/parkerbroadnax/idgraph/internal/hashing"
	"github.com/parkerbroadnax/idgraph/internal/ident"
)

var update = flag.Bool("update", false, "rewrite golden files")

// id builds a readable fake digest: id(ident.Email, "e1") is "e1e1…e1".
func id(t ident.Type, pat string) ident.Hashed {
	return ident.Hashed{Type: t, Value: strings.Repeat(pat, 32)}
}

func build(t testing.TB, maxIPDegree int, records ...[]ident.Hashed) *Graph {
	t.Helper()
	b, err := NewBuilder(maxIPDegree)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range records {
		if err := b.Add(r); err != nil {
			t.Fatalf("record %d: %v", i, err)
		}
	}
	g, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func mustFind(t *testing.T, g *Graph, h ident.Hashed) ClusterID {
	t.Helper()
	c, st := g.Lookup(h)
	if st != Found {
		t.Fatalf("Lookup(%s:%.2s) = %v, want found", h.Type, h.Value, st)
	}
	return c
}

func TestLinking(t *testing.T) {
	var (
		e1, e2 = id(ident.Email, "e1"), id(ident.Email, "e2")
		c1, c2 = id(ident.CTV, "c1"), id(ident.CTV, "c2")
		m1, m2 = id(ident.MAID, "a1"), id(ident.MAID, "a2")
		ip1    = id(ident.IP, "01")
		ipS    = id(ident.IP, "f1")
	)

	t.Run("same record links", func(t *testing.T) {
		g := build(t, 1, []ident.Hashed{e1, c1})
		if mustFind(t, g, e1) != mustFind(t, g, c1) {
			t.Fatal("identifiers in one record should share a cluster")
		}
	})

	t.Run("transitive across records", func(t *testing.T) {
		// e1-c1, c1-m1, m1-c2: e1 and c2 never appear together.
		g := build(t, 1, []ident.Hashed{e1, c1}, []ident.Hashed{c1, m1}, []ident.Hashed{m1, c2})
		if mustFind(t, g, e1) != mustFind(t, g, c2) {
			t.Fatal("linking should be transitive")
		}
		if g.Stats().Clusters != 1 || g.ClusterSize(mustFind(t, g, e1)) != 4 {
			t.Fatalf("stats = %+v, want 1 cluster of 4", g.Stats())
		}
	})

	t.Run("unrelated stay apart", func(t *testing.T) {
		g := build(t, 1, []ident.Hashed{e1, c1}, []ident.Hashed{e2, c2})
		if mustFind(t, g, e1) == mustFind(t, g, e2) {
			t.Fatal("unrelated records merged")
		}
	})

	t.Run("unique ip aliases its household", func(t *testing.T) {
		g := build(t, 1, []ident.Hashed{e1, ip1})
		if mustFind(t, g, ip1) != mustFind(t, g, e1) {
			t.Fatal("trusted IP should resolve to its household")
		}
	})

	t.Run("shared ip never merges", func(t *testing.T) {
		g := build(t, 1, []ident.Hashed{e1, ipS}, []ident.Hashed{m2, ipS})
		if mustFind(t, g, e1) == mustFind(t, g, m2) {
			t.Fatal("households merged through a shared IP")
		}
		if _, st := g.Lookup(ipS); st != Shared {
			t.Fatalf("shared IP lookup = %v, want shared_ip", st)
		}
	})

	t.Run("ip-only observation counts toward degree", func(t *testing.T) {
		g := build(t, 1, []ident.Hashed{e1, ipS}, []ident.Hashed{ipS})
		if _, st := g.Lookup(ipS); st != Shared {
			t.Fatalf("lookup = %v, want shared_ip", st)
		}
	})

	t.Run("higher cap joins split observations", func(t *testing.T) {
		g := build(t, 2, []ident.Hashed{e1, ip1}, []ident.Hashed{m1, ip1})
		if mustFind(t, g, e1) != mustFind(t, g, m1) {
			t.Fatal("cap 2 should join two observations via their IP")
		}
	})

	t.Run("cap zero ignores ips", func(t *testing.T) {
		g := build(t, 0, []ident.Hashed{e1, ip1})
		if _, st := g.Lookup(ip1); st != Shared {
			t.Fatalf("lookup = %v, want shared_ip", st)
		}
	})

	t.Run("degree measured before ip unions", func(t *testing.T) {
		// With cap 2: ip1 sees {A, B} and ipS sees {B, C}. Each is degree 2
		// on the strong graph, so both are trusted and A, B, C end up in
		// one cluster. If degrees were measured after applying ip1, ipS
		// would see {A∪B, C} and the result would depend on map order.
		// Building it many times checks the result is stable.
		for range 20 {
			g := build(t, 2,
				[]ident.Hashed{e1, ip1}, []ident.Hashed{c1, ip1, ipS}, []ident.Hashed{m1, ipS})
			if mustFind(t, g, e1) != mustFind(t, g, m1) {
				t.Fatal("expected one cluster")
			}
		}
	})

	t.Run("unknown", func(t *testing.T) {
		g := build(t, 1, []ident.Hashed{e1})
		for _, h := range []ident.Hashed{e2, {Type: ident.Email, Value: "nothex"}} {
			if _, st := g.Lookup(h); st != NotFound {
				t.Errorf("Lookup(%q) = %v, want not_found", h.Value, st)
			}
		}
	})
}

func TestAddErrors(t *testing.T) {
	good := id(ident.Email, "e1")
	tests := []struct {
		name string
		rec  []ident.Hashed
	}{
		{"empty", nil},
		{"bad type", []ident.Hashed{{Type: "phone", Value: good.Value}}},
		{"short digest", []ident.Hashed{{Type: ident.Email, Value: "abcd"}}},
		{"non-hex digest", []ident.Hashed{{Type: ident.Email, Value: strings.Repeat("zz", 32)}}},
		{"bad id after good one", []ident.Hashed{good, {Type: ident.CTV, Value: "x"}}},
		{"same digest as ip and email", []ident.Hashed{{Type: ident.IP, Value: good.Value}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := NewBuilder(1)
			if err != nil {
				t.Fatal(err)
			}
			if err := b.Add([]ident.Hashed{good}); err != nil {
				t.Fatal(err)
			}
			before := b.uf.len()
			if err := b.Add(tt.rec); err == nil {
				t.Fatal("Add succeeded, want error")
			}
			if b.uf.len() != before || b.records != 1 {
				t.Fatal("failed Add changed the Builder")
			}
		})
	}
}

func TestBuilderLifecycle(t *testing.T) {
	if _, err := NewBuilder(-1); err == nil {
		t.Error("NewBuilder(-1) succeeded")
	}
	b, _ := NewBuilder(1)
	if _, err := b.Build(); err != nil {
		t.Fatalf("empty Build: %v", err)
	}
	if err := b.Add([]ident.Hashed{id(ident.Email, "e1")}); !errors.Is(err, ErrBuilt) {
		t.Errorf("Add after Build: %v, want ErrBuilt", err)
	}
	if _, err := b.Build(); !errors.Is(err, ErrBuilt) {
		t.Errorf("second Build: %v, want ErrBuilt", err)
	}
}

func TestParseDigest(t *testing.T) {
	lower := strings.Repeat("ab", 32)
	d1, err1 := ParseDigest(lower)
	d2, err2 := ParseDigest(strings.ToUpper(lower))
	if err1 != nil || err2 != nil || d1 != d2 || d1[0] != 0xab {
		t.Fatalf("ParseDigest: %v %v %x %x", err1, err2, d1, d2)
	}
	if n := testing.AllocsPerRun(100, func() { _, _ = ParseDigest(lower) }); n != 0 {
		t.Errorf("ParseDigest allocates %v times", n)
	}
}

func TestReadJSONL(t *testing.T) {
	t.Run("skips blank lines", func(t *testing.T) {
		in := "\n" + `{"household_id":"x","identifiers":[]}` + "\n  \n"
		n := 0
		if err := ReadJSONL(strings.NewReader(in), func(Record) error { n++; return nil }); err != nil || n != 1 {
			t.Fatalf("err=%v n=%d", err, n)
		}
	})
	t.Run("reports line number", func(t *testing.T) {
		in := `{"identifiers":[]}` + "\n{not json\n"
		err := ReadJSONL(strings.NewReader(in), func(Record) error { return nil })
		if err == nil || !strings.HasPrefix(err.Error(), "line 2:") {
			t.Fatalf("err = %v, want line 2 error", err)
		}
	})
	t.Run("callback error stops", func(t *testing.T) {
		stop := errors.New("stop")
		in := `{}` + "\n" + `{}` + "\n"
		n := 0
		err := ReadJSONL(strings.NewReader(in), func(Record) error { n++; return stop })
		if !errors.Is(err, stop) || n != 1 {
			t.Fatalf("err=%v n=%d", err, n)
		}
	})
}

// TestGolden pins graph resolution on a small hand-written fixture at
// several IP caps. The fixture covers transitivity across records, a
// shared IP (including an IP-only household behind it), a unique IP-only
// household, and one household seen twice with only its IP in common.
// Run `make golden` after an intentional change, and review the diff.
func TestGolden(t *testing.T) {
	recs := readFixture(t)
	var out bytes.Buffer
	for _, deg := range []int{0, 1, 2, 100} {
		b, _ := NewBuilder(deg)
		for _, r := range recs {
			if err := b.Add(r.Identifiers); err != nil {
				t.Fatal(err)
			}
		}
		g, err := b.Build()
		if err != nil {
			t.Fatal(err)
		}
		dump(&out, deg, g, recs)
	}

	path := filepath.Join("testdata", "fixture.golden.txt")
	if *update {
		if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update to create)", err)
	}
	if !bytes.Equal(out.Bytes(), want) {
		t.Errorf("output differs from %s; run with -update if intentional\n got:\n%s", path, out.Bytes())
	}
}

func readFixture(t *testing.T) []Record {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "fixture.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var recs []Record
	if err := ReadJSONL(f, func(r Record) error { recs = append(recs, r); return nil }); err != nil {
		t.Fatal(err)
	}
	return recs
}

func dump(w *bytes.Buffer, deg int, g *Graph, recs []Record) {
	st := g.Stats()
	fmt.Fprintf(w, "== max_ip_degree=%d ==\n", deg)
	fmt.Fprintf(w, "stats: records=%d nodes=%d ips=%d shared_ips=%d clusters=%d largest=%d\n",
		st.Records, st.Nodes, st.IPs, st.SharedIPs, st.Clusters, st.LargestCluster)
	ev := NewEvaluator(g)
	for _, r := range recs {
		ev.Add(r)
		fmt.Fprintf(w, "%-5s", r.HouseholdID)
		for _, h := range r.Identifiers {
			c, s := g.Lookup(h)
			res := s.String()
			if s == Found {
				res = fmt.Sprintf("c%d", c)
			}
			fmt.Fprintf(w, "  %s:%.2s->%s", h.Type, h.Value, res)
		}
		fmt.Fprintln(w)
	}
	a := ev.Result()
	fmt.Fprintf(w, "accuracy: households=%d exact=%d falsely_merged=%d split=%d unresolved=%d merged_clusters=%d\n\n",
		a.Households, a.Exact, a.FalselyMerged, a.Split, a.Unresolved, a.MergedClusters)
}

// genRecords returns generator output as ingest records, with ground truth.
func genRecords(t testing.TB, cfg gen.Config) []Record {
	t.Helper()
	h, err := hashing.New([]byte("test-salt-0123456789abcdef"))
	if err != nil {
		t.Fatal(err)
	}
	var recs []Record
	if err := gen.Generate(cfg, h, func(hh gen.Household) error {
		recs = append(recs, Record{HouseholdID: hh.HouseholdID, Identifiers: hh.Identifiers})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return recs
}

func evaluate(t testing.TB, deg int, recs []Record) (*Graph, Accuracy) {
	t.Helper()
	b, _ := NewBuilder(deg)
	for _, r := range recs {
		if err := b.Add(r.Identifiers); err != nil {
			t.Fatal(err)
		}
	}
	g, err := b.Build()
	if err != nil {
		t.Fatal(err)
	}
	ev := NewEvaluator(g)
	for _, r := range recs {
		ev.Add(r)
	}
	return g, ev.Result()
}

// TestAgainstGenerator is the end-to-end property check: on synthetic data
// with heavy shared-IP noise, the default cap must never merge two real
// households, and a naive "union everything" graph must.
func TestAgainstGenerator(t *testing.T) {
	recs := genRecords(t, gen.Config{Households: 5000, Seed: 1, SharedIPRate: 0.2})

	_, def := evaluate(t, DefaultMaxIPDegree, recs)
	if def.FalselyMerged != 0 || def.Split != 0 {
		t.Errorf("default cap: %+v, want no merges or splits", def)
	}
	if def.Households != 5000 || def.Exact+def.Unresolved != 5000 {
		t.Errorf("default cap: %+v, want every household exact or unresolved", def)
	}
	if def.Unresolved == 0 {
		t.Error("expected some IP-only households behind shared IPs to be unresolved")
	}

	_, naive := evaluate(t, 1<<30, recs)
	if naive.FalselyMerged == 0 {
		t.Errorf("naive cap: %+v, expected false merges through shared IPs", naive)
	}
}

func TestDeterministic(t *testing.T) {
	recs := genRecords(t, gen.Config{Households: 2000, Seed: 3, SharedIPRate: 0.1})
	g1, _ := evaluate(t, 2, recs)
	g2, _ := evaluate(t, 2, recs)
	for _, r := range recs {
		for _, h := range r.Identifiers {
			c1, s1 := g1.Lookup(h)
			c2, s2 := g2.Lookup(h)
			if c1 != c2 || s1 != s2 {
				t.Fatalf("builds disagree: %v/%v vs %v/%v", c1, s1, c2, s2)
			}
		}
	}
}

// TestConcurrentLookups is meaningful under -race: a Graph that still ran
// union-find's find (with its path-compression writes) on the read path
// would be reported as a data race here.
func TestConcurrentLookups(t *testing.T) {
	recs := genRecords(t, gen.Config{Households: 1000, Seed: 5, SharedIPRate: 0.1})
	g, _ := evaluate(t, DefaultMaxIPDegree, recs)

	want := make(map[string]ClusterID)
	for _, r := range recs {
		for _, h := range r.Identifiers {
			want[h.Value], _ = g.Lookup(h)
		}
	}
	var wg sync.WaitGroup
	for w := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range len(recs) {
				r := recs[(i+w*61)%len(recs)]
				for _, h := range r.Identifiers {
					if c, _ := g.Lookup(h); c != want[h.Value] {
						t.Errorf("concurrent lookup mismatch for %.8s", h.Value)
						return
					}
				}
			}
		}()
	}
	wg.Wait()
}

func BenchmarkLookup(b *testing.B) {
	for _, n := range []int{10_000, 100_000} {
		b.Run(fmt.Sprintf("households=%d", n), func(b *testing.B) {
			recs := genRecords(b, gen.Config{Households: n, Seed: 1, SharedIPRate: 0.05})
			g, _ := evaluate(b, DefaultMaxIPDegree, recs)
			var ids []ident.Hashed
			for _, r := range recs {
				ids = append(ids, r.Identifiers...)
			}
			b.ReportAllocs()
			i := 0
			for b.Loop() {
				g.Lookup(ids[i%len(ids)])
				i++
			}
		})
	}
}

func BenchmarkBuild(b *testing.B) {
	recs := genRecords(b, gen.Config{Households: 100_000, Seed: 1, SharedIPRate: 0.05})
	b.ReportAllocs()
	for b.Loop() {
		bl, _ := NewBuilder(DefaultMaxIPDegree)
		for _, r := range recs {
			if err := bl.Add(r.Identifiers); err != nil {
				b.Fatal(err)
			}
		}
		if _, err := bl.Build(); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseDigest(b *testing.B) {
	s := strings.Repeat("a7", 32)
	for b.Loop() {
		_, _ = ParseDigest(s)
	}
}
