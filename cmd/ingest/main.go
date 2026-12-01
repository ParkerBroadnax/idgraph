// Command ingest builds the identity graph from generator JSONL and reports
// graph stats, build cost, and accuracy against the generator's ground truth.
//
//	go run ./cmd/ingest -in data/households.jsonl -max-ip-degree 1
//
// The input is already hashed, so no salt is needed. Output contains only
// counts and timings, never identifier values.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"time"

	"github.com/parkerbroadnax/idgraph/internal/graph"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "ingest:", err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	in := fs.String("in", "", "input JSONL file (from cmd/gen)")
	deg := fs.Int("max-ip-degree", graph.DefaultMaxIPDegree,
		"most households an IP may be seen with and still be trusted (0 = never trust IPs)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *in == "" {
		return errors.New("-in is required")
	}

	b, err := graph.NewBuilder(*deg)
	if err != nil {
		return err
	}

	// Pass 1: build. The file is read twice rather than held in memory,
	// so a 1M-household file streams in constant memory per pass.
	var before runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	start := time.Now()
	if err := withFile(*in, func(r io.Reader) error { return graph.Ingest(r, b) }); err != nil {
		return err
	}
	g, err := b.Build()
	if err != nil {
		return err
	}
	elapsed := time.Since(start)
	var after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(g)

	// Pass 2: score against ground truth.
	ev := graph.NewEvaluator(g)
	if err := withFile(*in, func(r io.Reader) error {
		return graph.ReadJSONL(r, func(rec graph.Record) error { ev.Add(rec); return nil })
	}); err != nil {
		return err
	}

	st, acc := g.Stats(), ev.Result()
	pct := func(n int) float64 {
		if acc.Households == 0 {
			return 0
		}
		return 100 * float64(n) / float64(acc.Households)
	}
	heap := int64(after.HeapAlloc) - int64(before.HeapAlloc) //nolint:gosec // heap sizes fit in int64
	fmt.Fprintf(stdout, "max_ip_degree   %d\n", *deg)
	fmt.Fprintf(stdout, "records         %d\n", st.Records)
	fmt.Fprintf(stdout, "identifiers     %d (ips %d, shared %d)\n", st.Nodes, st.IPs, st.SharedIPs)
	fmt.Fprintf(stdout, "clusters        %d (largest %d identifiers)\n", st.Clusters, st.LargestCluster)
	fmt.Fprintf(stdout, "build time      %v\n", elapsed.Round(time.Millisecond))
	fmt.Fprintf(stdout, "graph heap      %.1f MiB\n", float64(heap)/(1<<20))
	fmt.Fprintf(stdout, "households      %d\n", acc.Households)
	fmt.Fprintf(stdout, "  exact         %d (%.2f%%)\n", acc.Exact, pct(acc.Exact))
	fmt.Fprintf(stdout, "  falsely merged %d (%.2f%%) in %d clusters\n", acc.FalselyMerged, pct(acc.FalselyMerged), acc.MergedClusters)
	fmt.Fprintf(stdout, "  split         %d (%.2f%%)\n", acc.Split, pct(acc.Split))
	fmt.Fprintf(stdout, "  unresolved    %d (%.2f%%)\n", acc.Unresolved, pct(acc.Unresolved))
	return nil
}

func withFile(path string, fn func(io.Reader) error) error {
	f, err := os.Open(path) //nolint:gosec // reading a user-named input file is the point
	if err != nil {
		return err
	}
	defer f.Close()
	return fn(f)
}
