// Command gen writes synthetic, hashed households as JSONL.
//
//	IDGRAPH_SALT=... go run ./cmd/gen -n 10000 -seed 1 -out data/households.jsonl
//
// The salt comes only from the IDGRAPH_SALT environment variable. A command-
// line flag would show up in shell history and in `ps` output, and the
// command has no default, so a placeholder secret can never be used by
// mistake.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/parkerbroadnax/idgraph/internal/gen"
	"github.com/parkerbroadnax/idgraph/internal/hashing"
)

func main() {
	if err := run(os.Args[1:], os.Getenv("IDGRAPH_SALT"), os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(args []string, salt string, stdout io.Writer) (err error) {
	fs := flag.NewFlagSet("gen", flag.ContinueOnError)
	n := fs.Int("n", 1000, "number of households")
	seed := fs.Uint64("seed", 1, "PRNG seed (same seed + salt => same output)")
	rate := fs.Float64("shared-ip-rate", 0.05, "fraction of households on a shared IP (0..1)")
	pool := fs.Int("shared-ip-pool", 0, "number of shared IPs (0 = n/50)")
	out := fs.String("out", "-", `output file ("-" for stdout)`)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if salt == "" {
		return errors.New("IDGRAPH_SALT is not set")
	}
	h, err := hashing.New([]byte(salt))
	if err != nil {
		return err
	}

	w := stdout
	if *out != "-" {
		f, err := os.Create(*out)
		if err != nil {
			return err
		}
		defer func() {
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}()
		w = f
	}
	return gen.WriteJSONL(w, gen.Config{
		Households:   *n,
		Seed:         *seed,
		SharedIPRate: *rate,
		SharedIPPool: *pool,
	}, h)
}
