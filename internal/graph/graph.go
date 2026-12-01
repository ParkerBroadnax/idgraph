// Package graph builds an identity graph: it links hashed identifiers that
// belong to the same household and answers "which household is this
// identifier?" at bid time.
//
// # Model
//
// Every distinct hashed identifier is a node. An ingest record is a set of
// identifiers observed together (for example, a login on a CTV app gives an
// email, a device ID, and the router's IP). Linking is transitive: if record
// 1 links email→ctv and record 2 links ctv→maid, all three are one household.
// That is exactly the equivalence-closure problem union-find solves.
//
// # Strong vs. weak identifiers
//
// Emails, CTV IDs, and MAIDs are "strong": each belongs to one household, so
// co-occurring strong identifiers are unioned right away.
//
// IPs are "weak". Carrier-grade NAT, apartment buildings, and campus
// networks put many unrelated households behind one address. If IPs were
// unioned like everything else, one busy CGNAT address would chain
// thousands of households into one giant false cluster. Union-find can't
// undo a union, so the defense has to come before the union.
//
// The rule: an IP's degree is the number of distinct households it was seen
// with, measured on the strong-only graph (each IP-only observation counts
// as its own anonymous household). An IP with degree <= MaxIPDegree is
// trusted and unioned with those households. Above that it is marked shared
// and never unioned, and looking it up returns Shared instead of a guess.
// This favors precision over recall: in ad serving, a wrong match means
// wrong targeting and a broken frequency cap, which is worse than no match.
//
// # Build, then freeze
//
// Ingest is single-threaded and goes through a Builder. Build resolves every
// node to its root once and stores the result as a flat []ClusterID. The
// resulting Graph is immutable: a lookup is one map read and one slice
// index, with no find and therefore no path-compression writes, so any
// number of goroutines can read it with no locks.
package graph

import (
	"errors"
	"fmt"
	"math"

	"github.com/parkerbroadnax/idgraph/internal/ident"
)

// Digest is a decoded HMAC-SHA256 value. Keying maps by [32]byte instead of
// the 64-char hex string halves key memory and removes pointers from the
// map entirely (a string key is a pointer plus a length), so the garbage
// collector doesn't have to scan the index. On a multi-million-entry map
// that is a noticeable GC saving.
type Digest [32]byte

// ParseDigest decodes a 64-character hex HMAC value. It doesn't allocate,
// which matters because it runs on every bid-time lookup.
func ParseDigest(s string) (Digest, error) {
	var d Digest
	if len(s) != 2*len(d) {
		return d, fmt.Errorf("graph: digest must be %d hex chars, got %d", 2*len(d), len(s))
	}
	// Decode with a 256-entry table and check validity once at the end, so
	// the loop has no data-dependent branches. Profiling showed the
	// original switch-per-character version was half the cost of a lookup.
	var bad byte
	for i := range d {
		hi, lo := unhexTable[s[2*i]], unhexTable[s[2*i+1]]
		bad |= hi | lo
		d[i] = hi<<4 | lo&0x0f
	}
	if bad&invalidHex != 0 {
		return Digest{}, errors.New("graph: digest has a non-hex character")
	}
	return d, nil
}

// invalidHex marks non-hex bytes in unhexTable. Valid entries are 0..15,
// so the bit never appears in them.
const invalidHex = 0x80

var unhexTable = func() (t [256]byte) {
	for i := range t {
		t[i] = invalidHex
	}
	for c := '0'; c <= '9'; c++ {
		t[c] = byte(c - '0')
	}
	for c := 'a'; c <= 'f'; c++ {
		t[c] = byte(c-'a') + 10
		t[c-'a'+'A'] = byte(c-'a') + 10
	}
	return t
}()

// ClusterID identifies a resolved household. IDs are dense (0..Clusters-1)
// and assigned in order of first appearance in the input, so the same input
// always produces the same IDs.
type ClusterID uint32

// NoCluster is the cluster of a shared IP node.
const NoCluster ClusterID = math.MaxUint32

// Status is the outcome of a lookup.
type Status uint8

// Lookup outcomes.
const (
	NotFound Status = iota // identifier never ingested
	Found                  // resolved to a cluster
	Shared                 // known IP, but seen with too many households to trust
)

func (s Status) String() string {
	switch s {
	case NotFound:
		return "not_found"
	case Found:
		return "found"
	case Shared:
		return "shared_ip"
	}
	return fmt.Sprintf("Status(%d)", uint8(s))
}

// DefaultMaxIPDegree trusts an IP only if it was seen with exactly one
// household. With that setting an IP can be an alias for a household but
// can never merge two households. Raise it to let an IP join observations
// of one household that share no strong identifier, at the cost of false
// merges behind shared IPs. Tune it against labeled data (see Evaluator).
const DefaultMaxIPDegree = 1

// maxNodes keeps node IDs inside int32, which keeps the union-find arrays
// at 8 bytes per node.
const maxNodes = math.MaxInt32

// Builder accumulates records and builds a Graph. It is not safe for
// concurrent use; ingest is a batch job, and a single writer avoids locks
// in the hottest loop.
type Builder struct {
	maxIPDegree int
	index       map[Digest]int32
	isIP        []bool
	uf          unionFind
	ips         map[int32]*ipObs
	records     int
	built       bool

	scratch []parsedID // reused across Add calls
}

// ipObs records what one IP node was seen with.
type ipObs struct {
	anchors []int32 // one strong node per record that also had a strong identifier
	ipOnly  int     // records where IPs were the only identifiers
}

type parsedID struct {
	d    Digest
	isIP bool
}

// NewBuilder returns a Builder. maxIPDegree is the most households an IP
// may be seen with and still be trusted (see the package doc). 0 means IPs
// never resolve.
func NewBuilder(maxIPDegree int) (*Builder, error) {
	if maxIPDegree < 0 {
		return nil, fmt.Errorf("graph: maxIPDegree must be >= 0, got %d", maxIPDegree)
	}
	return &Builder{
		maxIPDegree: maxIPDegree,
		index:       make(map[Digest]int32),
		ips:         make(map[int32]*ipObs),
	}, nil
}

// Errors returned by Add and Build.
var (
	ErrBuilt       = errors.New("graph: Builder already built")
	ErrEmptyRecord = errors.New("graph: record has no identifiers")
)

// Add ingests one record: a set of identifiers observed together. A record
// is validated in full before anything changes, so a bad record leaves the
// Builder exactly as it was.
func (b *Builder) Add(ids []ident.Hashed) error {
	if b.built {
		return ErrBuilt
	}
	if len(ids) == 0 {
		return ErrEmptyRecord
	}

	// Validate the whole record before changing anything.
	b.scratch = b.scratch[:0]
	newNodes := 0
	for _, id := range ids {
		if !id.Type.Valid() {
			return fmt.Errorf("graph: unknown identifier type %q", id.Type)
		}
		d, err := ParseDigest(id.Value)
		if err != nil {
			return err
		}
		isIP := id.Type == ident.IP
		if n, ok := b.index[d]; ok {
			if b.isIP[n] != isIP {
				// Hashing is domain-separated by type, so an IP and a
				// non-IP can't share a digest unless the input is corrupt.
				return fmt.Errorf("graph: digest %.8s… seen as both ip and non-ip", id.Value)
			}
		} else {
			newNodes++
		}
		b.scratch = append(b.scratch, parsedID{d, isIP})
	}
	if b.uf.len()+newNodes > maxNodes {
		return fmt.Errorf("graph: more than %d identifiers", maxNodes)
	}

	// Union every strong identifier with the first one (the anchor).
	anchor := int32(-1)
	for _, p := range b.scratch {
		if p.isIP {
			continue
		}
		n := b.node(p)
		if anchor < 0 {
			anchor = n
		} else {
			b.uf.union(anchor, n)
		}
	}
	// Don't union IPs yet; just record what each one was seen with. Build
	// decides which IPs to trust once their degree is known.
	for _, p := range b.scratch {
		if !p.isIP {
			continue
		}
		n := b.node(p)
		o := b.ips[n]
		if anchor >= 0 {
			// Skip immediate repeats so a household seen many times in a
			// row doesn't grow the list. Build deduplicates fully.
			if k := len(o.anchors); k == 0 || o.anchors[k-1] != anchor {
				o.anchors = append(o.anchors, anchor)
			}
		} else {
			o.ipOnly++
		}
	}
	b.records++
	return nil
}

// node returns the node for p, creating it on first sight.
func (b *Builder) node(p parsedID) int32 {
	if n, ok := b.index[p.d]; ok {
		return n
	}
	n := b.uf.add()
	b.index[p.d] = n
	b.isIP = append(b.isIP, p.isIP)
	if p.isIP {
		b.ips[n] = &ipObs{}
	}
	return n
}

// Build resolves IPs, freezes the union-find, and returns an immutable
// Graph. The Builder hands its memory over to the Graph and can't be used
// afterwards.
func (b *Builder) Build() (*Graph, error) {
	if b.built {
		return nil, ErrBuilt
	}
	b.built = true
	n := b.uf.len()

	// Phase 1: decide each IP's fate against the strong-only partition.
	// All degrees are measured before any IP union is applied. Otherwise a
	// trusted IP could merge two households and change the degree measured
	// for the next IP, and the result would depend on map iteration order.
	shared := make([]bool, n)
	type ipLink struct {
		ip    int32
		roots []int32
	}
	var links []ipLink
	sharedIPs := 0
	for ip, o := range b.ips {
		roots := distinctRoots(&b.uf, o.anchors)
		if len(roots)+o.ipOnly > b.maxIPDegree {
			shared[ip] = true
			sharedIPs++
			continue
		}
		links = append(links, ipLink{ip, roots})
	}

	// Phase 2: apply the trusted IP unions. Union order can change which
	// node becomes a root, but never the final partition.
	for _, l := range links {
		for _, r := range l.roots {
			b.uf.union(l.ip, r)
		}
	}

	// Phase 3: freeze. Number clusters by their lowest node ID, so IDs
	// depend only on input order (never on map order or union order).
	cluster := make([]ClusterID, n)
	rootCluster := make([]ClusterID, n)
	for i := range rootCluster {
		rootCluster[i] = NoCluster
	}
	var sizes []int32
	for i := range n {
		if shared[i] {
			cluster[i] = NoCluster
			continue
		}
		r := b.uf.find(int32(i)) //nolint:gosec // i < n <= maxNodes
		c := rootCluster[r]
		if c == NoCluster {
			c = ClusterID(len(sizes)) //nolint:gosec // clusters <= nodes <= maxNodes
			rootCluster[r] = c
			sizes = append(sizes, 0)
		}
		cluster[i] = c
		sizes[c]++
	}

	st := Stats{
		Records:   b.records,
		Nodes:     n,
		IPs:       len(b.ips),
		SharedIPs: sharedIPs,
		Clusters:  len(sizes),
	}
	for _, s := range sizes {
		st.LargestCluster = max(st.LargestCluster, int(s))
	}

	g := &Graph{index: b.index, cluster: cluster, sizes: sizes, stats: st}
	// Release Builder-only state; the index now belongs to the Graph.
	b.index, b.isIP, b.ips, b.uf, b.scratch = nil, nil, nil, unionFind{}, nil
	return g, nil
}

func distinctRoots(uf *unionFind, anchors []int32) []int32 {
	var roots []int32
	seen := make(map[int32]struct{}, len(anchors))
	for _, a := range anchors {
		r := uf.find(a)
		if _, ok := seen[r]; !ok {
			seen[r] = struct{}{}
			roots = append(roots, r)
		}
	}
	return roots
}

// Stats summarizes a built Graph.
type Stats struct {
	Records        int // records ingested
	Nodes          int // distinct identifiers
	IPs            int // distinct IP identifiers
	SharedIPs      int // IPs above MaxIPDegree (never unioned)
	Clusters       int // resolved households
	LargestCluster int // identifiers in the biggest cluster
}

// Graph is an immutable, resolved identity graph. It is safe for concurrent
// use by any number of goroutines without locking.
type Graph struct {
	index   map[Digest]int32
	cluster []ClusterID // node -> cluster (NoCluster for shared IPs)
	sizes   []int32     // cluster -> identifier count
	stats   Stats
}

// Lookup resolves one hashed identifier.
//
// The identifier's type isn't part of the key. The hash already includes
// the type (domain separation in package hashing), so two types can't
// collide, and an extra type check would add nothing but a branch.
func (g *Graph) Lookup(id ident.Hashed) (ClusterID, Status) {
	d, err := ParseDigest(id.Value)
	if err != nil {
		return NoCluster, NotFound
	}
	return g.LookupDigest(d)
}

// LookupDigest is Lookup for an already-decoded digest.
func (g *Graph) LookupDigest(d Digest) (ClusterID, Status) {
	n, ok := g.index[d]
	if !ok {
		return NoCluster, NotFound
	}
	c := g.cluster[n]
	if c == NoCluster {
		return NoCluster, Shared
	}
	return c, Found
}

// ClusterSize returns the number of identifiers in cluster c, or 0 if c is
// out of range.
func (g *Graph) ClusterSize(c ClusterID) int {
	if int(c) >= len(g.sizes) {
		return 0
	}
	return int(g.sizes[c])
}

// Stats returns summary counts for the graph.
func (g *Graph) Stats() Stats { return g.stats }
