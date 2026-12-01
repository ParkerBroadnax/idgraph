package graph

// Evaluator scores a Graph against ground truth.
//
// Feed it the same labeled records that were ingested (with Add), then call
// Result. This is how MaxIPDegree is tuned: the generator knows which
// household every identifier really belongs to, so it can count the
// mistakes the graph made. Production identity graphs are evaluated the
// same way, against a smaller labeled "truth set".
//
// A record resolves to the cluster of its first identifier that resolves.
// Every resolvable identifier in one record lands in the same cluster
// (strong ones are unioned, trusted IPs are unioned with them), so the
// choice of identifier doesn't matter.
type Evaluator struct {
	g          *Graph
	hhClusters map[string]map[ClusterID]struct{}
	clusterHHs map[ClusterID]map[string]struct{}
}

// NewEvaluator returns an Evaluator for g.
func NewEvaluator(g *Graph) *Evaluator {
	return &Evaluator{
		g:          g,
		hhClusters: make(map[string]map[ClusterID]struct{}),
		clusterHHs: make(map[ClusterID]map[string]struct{}),
	}
}

// Add scores one labeled record.
func (e *Evaluator) Add(rec Record) {
	cs, ok := e.hhClusters[rec.HouseholdID]
	if !ok {
		cs = make(map[ClusterID]struct{})
		e.hhClusters[rec.HouseholdID] = cs
	}
	c, ok := e.resolve(rec)
	if !ok {
		return
	}
	cs[c] = struct{}{}
	hs, ok := e.clusterHHs[c]
	if !ok {
		hs = make(map[string]struct{})
		e.clusterHHs[c] = hs
	}
	hs[rec.HouseholdID] = struct{}{}
}

func (e *Evaluator) resolve(rec Record) (ClusterID, bool) {
	for _, id := range rec.Identifiers {
		if c, st := e.g.Lookup(id); st == Found {
			return c, true
		}
	}
	return NoCluster, false
}

// Accuracy counts how well the graph rebuilt the true households. Every
// count except MergedClusters is a number of true households.
//
// The two error kinds pull against each other: raising MaxIPDegree lowers
// Split (an IP can join a household's separate observations) and raises
// FalselyMerged (an IP can join unrelated households).
type Accuracy struct {
	Households     int // distinct ground-truth households
	Resolved       int // at least one record resolves to a cluster
	Unresolved     int // no record resolves (for example, IP-only behind a shared IP)
	Exact          int // resolved to exactly one cluster that holds only this household
	FalselyMerged  int // shares a cluster with at least one other household
	Split          int // spread across more than one cluster
	MergedClusters int // clusters holding more than one household
}

// Result returns the accuracy counts so far.
func (e *Evaluator) Result() Accuracy {
	a := Accuracy{Households: len(e.hhClusters)}
	for _, hs := range e.clusterHHs {
		if len(hs) > 1 {
			a.MergedClusters++
		}
	}
	for _, cs := range e.hhClusters {
		if len(cs) == 0 {
			a.Unresolved++
			continue
		}
		a.Resolved++
		merged := false
		for c := range cs {
			if len(e.clusterHHs[c]) > 1 {
				merged = true
				break
			}
		}
		if merged {
			a.FalselyMerged++
		}
		if len(cs) > 1 {
			a.Split++
		}
		if !merged && len(cs) == 1 {
			a.Exact++
		}
	}
	return a
}
