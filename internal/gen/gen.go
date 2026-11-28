// Package gen generates synthetic households for the identity graph.
//
// No real personal data is involved. Emails use the reserved example.com
// domain (RFC 2606), and IPs come from private and carrier-grade-NAT ranges
// (RFC 1918, RFC 6598). Raw identifiers exist only inside this package; every
// identifier is hashed before it is emitted.
//
// Output is deterministic: the same Config, seed, and salt always produce the
// same bytes. That allows golden-file tests and benchmark runs that can be
// reproduced.
package gen

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/netip"

	"github.com/parkerbroadnax/idgraph/internal/hashing"
	"github.com/parkerbroadnax/idgraph/internal/ident"
)

// Source says who owns the data behind a segment.
type Source string

// Data sources, in the white paper's sense.
const (
	FirstParty  Source = "1P" // the publisher's own data
	SecondParty Source = "2P" // a partner's first-party data, shared directly
	ThirdParty  Source = "3P" // bought from a data provider
)

// Segment is an audience label attached to a household.
type Segment struct {
	Name   string `json:"name"`
	Source Source `json:"source"`
}

// Catalog is the fixed set of segments the generator assigns from.
var Catalog = []Segment{
	{"sports_fans", FirstParty},
	{"cord_cutters", FirstParty},
	{"family_viewers", FirstParty},
	{"streaming_bingers", SecondParty},
	{"auto_intenders", SecondParty},
	{"new_movers", ThirdParty},
	{"luxury_shoppers", ThirdParty},
	{"pet_owners", ThirdParty},
}

// Household is one emitted record.
//
// HouseholdID is ground truth. A real ingest pipeline never sees it; it
// receives only identifiers observed together. It is included so later
// milestones can measure how accurately the union-find graph rebuilds
// households, including false merges caused by shared IPs.
type Household struct {
	HouseholdID string         `json:"household_id"`
	Identifiers []ident.Hashed `json:"identifiers"`
	Segments    []Segment      `json:"segments"`
}

// Limits on the shape of a household.
const (
	MinIdentifiers = 1
	MaxIdentifiers = 5
	MaxSegments    = 4
	// MaxHouseholds is the limit set by the unique-IP scheme (one 10.0.0.0/8
	// address per household).
	MaxHouseholds = 1 << 24
)

// Config controls generation.
type Config struct {
	Households int    // number of households, 1..MaxHouseholds
	Seed       uint64 // PRNG seed; same seed => same output

	// SharedIPRate is the fraction of households whose IP is drawn from a
	// small shared pool instead of being unique. This simulates CGNAT,
	// apartment buildings, and campus networks: one IP, many unrelated
	// households. This is the noise the identity graph must tolerate.
	SharedIPRate float64
	// SharedIPPool is the number of shared IPs. 0 means Households/50
	// (at least 1).
	SharedIPPool int
}

func (c *Config) validate() error {
	if c.Households < 1 || c.Households > MaxHouseholds {
		return fmt.Errorf("gen: Households must be in [1, %d], got %d", MaxHouseholds, c.Households)
	}
	if c.SharedIPRate < 0 || c.SharedIPRate > 1 {
		return fmt.Errorf("gen: SharedIPRate must be in [0, 1], got %v", c.SharedIPRate)
	}
	if c.SharedIPPool < 0 {
		return errors.New("gen: SharedIPPool must be >= 0")
	}
	if c.SharedIPPool == 0 {
		c.SharedIPPool = max(1, c.Households/50)
	}
	return nil
}

// Generate produces cfg.Households households, calling emit for each in
// order. Streaming through a callback keeps memory flat, so 1M households
// cost about as much memory as 10.
func Generate(cfg Config, h *hashing.Hasher, emit func(Household) error) error {
	if h == nil {
		return errors.New("gen: nil Hasher")
	}
	if err := cfg.validate(); err != nil {
		return err
	}

	// math/rand/v2 PCG: fast, seedable, reproducible. Not cryptographically
	// secure, which is fine because this is test data, not secrets.
	rng := rand.New(rand.NewPCG(cfg.Seed, cfg.Seed^0x9e3779b97f4a7c15)) //nolint:gosec // synthetic data, not security-sensitive

	pool := make([]string, cfg.SharedIPPool)
	for i := range pool {
		pool[i] = sharedIP(i)
	}

	ids := make([]ident.Hashed, 0, MaxIdentifiers)
	for i := range cfg.Households {
		ids = ids[:0]
		add := func(t ident.Type, raw string) error {
			hid, err := h.HashIdentifier(t, raw)
			if err != nil {
				return fmt.Errorf("gen: household %d: %w", i, err)
			}
			ids = append(ids, hid)
			return nil
		}

		// Every household has exactly one IP (as a CTV household on one
		// router would), plus 0-4 device or login identifiers.
		ip := uniqueIP(i)
		if rng.Float64() < cfg.SharedIPRate {
			ip = pool[rng.IntN(len(pool))]
		}
		if err := add(ident.IP, ip); err != nil {
			return err
		}

		extra := rng.IntN(MaxIdentifiers - MinIdentifiers + 1) // 0..4
		for k := range extra {
			var t ident.Type
			var raw string
			switch rng.IntN(3) {
			case 0:
				t, raw = ident.Email, fmt.Sprintf("user%d.%d@example.com", i, k)
			case 1:
				t, raw = ident.CTV, uuid(rng)
			default:
				t, raw = ident.MAID, uuid(rng)
			}
			if err := add(t, raw); err != nil {
				return err
			}
		}

		hh := Household{
			HouseholdID: fmt.Sprintf("hh-%07d", i),
			Identifiers: append([]ident.Hashed(nil), ids...),
			Segments:    pickSegments(rng),
		}
		if err := emit(hh); err != nil {
			return err
		}
	}
	return nil
}

// WriteJSONL writes households as JSON Lines (one object per line). JSONL
// streams, can be appended to, splits cleanly for parallel ingest, and is
// readable with jq or head.
func WriteJSONL(w io.Writer, cfg Config, h *hashing.Hasher) error {
	bw := bufio.NewWriterSize(w, 64<<10)
	enc := json.NewEncoder(bw) // Encode appends '\n'
	if err := Generate(cfg, h, func(hh Household) error { return enc.Encode(hh) }); err != nil {
		return err
	}
	return bw.Flush()
}

// pickSegments selects 0..MaxSegments distinct segments, in catalog order
// so output is stable.
func pickSegments(rng *rand.Rand) []Segment {
	n := rng.IntN(MaxSegments + 1)
	perm := rng.Perm(len(Catalog))[:n]
	chosen := make([]bool, len(Catalog))
	for _, p := range perm {
		chosen[p] = true
	}
	out := make([]Segment, 0, n)
	for i, ok := range chosen {
		if ok {
			out = append(out, Catalog[i])
		}
	}
	return out
}

// uniqueIP maps household index i to a distinct address in 10.0.0.0/8.
func uniqueIP(i int) string {
	return netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}).String()
}

// sharedIP maps pool index i to an address in the 100.64.0.0/10 CGNAT range,
// which never overlaps with uniqueIP.
func sharedIP(i int) string {
	return netip.AddrFrom4([4]byte{100, 64 + byte(i>>16)&0x3f, byte(i >> 8), byte(i)}).String()
}

// uuid returns a random RFC 4122 version-4 UUID string drawn from rng.
func uuid(rng *rand.Rand) string {
	var b [16]byte
	hi, lo := rng.Uint64(), rng.Uint64()
	for i := range 8 {
		b[i] = byte(hi >> (56 - 8*i))
		b[8+i] = byte(lo >> (56 - 8*i))
	}
	b[6] = b[6]&0x0f | 0x40 // version 4
	b[8] = b[8]&0x3f | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
