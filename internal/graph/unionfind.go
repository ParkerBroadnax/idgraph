package graph

// unionFind is a disjoint-set forest over dense int32 node IDs.
//
// Two classic optimizations together make find and union run in amortized
// O(α(n)) time, where α is the inverse Ackermann function (at most 4 for
// any n that fits in memory), so in practice it is constant time:
//
//   - Union by size: the smaller tree is attached under the larger one, so
//     trees stay shallow (depth is at most log2 n even without compression).
//     Union by rank gives the same bound; size is used here because the
//     cluster size is useful in its own right (stats, the largest-cluster
//     check).
//   - Path halving: during find, every node on the path is pointed at its
//     grandparent. It is a one-pass, iterative form of path compression: no
//     recursion, no second loop, and the same asymptotic bound.
//
// Nodes are int32 indexes into flat slices rather than pointers. Two int32
// slices are 8 bytes per node, have no pointers for the GC to scan, and are
// cache-friendly. The same layout carries over directly to the C++ port
// planned for Milestone 7.
//
// find mutates the forest (path halving), so a unionFind is NOT safe for
// concurrent use, not even for "reads". That is why the Builder freezes
// it into a plain lookup table before any concurrent reader sees it.
type unionFind struct {
	parent []int32
	size   []int32
}

// add creates a new singleton set and returns its node ID. The caller must
// keep the node count below maxNodes.
func (u *unionFind) add() int32 {
	n := int32(len(u.parent)) //nolint:gosec // bounded by maxNodes in Builder
	u.parent = append(u.parent, n)
	u.size = append(u.size, 1)
	return n
}

func (u *unionFind) len() int { return len(u.parent) }

// find returns the root of x's set.
func (u *unionFind) find(x int32) int32 {
	for u.parent[x] != x {
		u.parent[x] = u.parent[u.parent[x]] // path halving
		x = u.parent[x]
	}
	return x
}

// union merges the sets that contain a and b and returns the new root.
func (u *unionFind) union(a, b int32) int32 {
	ra, rb := u.find(a), u.find(b)
	if ra == rb {
		return ra
	}
	if u.size[ra] < u.size[rb] {
		ra, rb = rb, ra
	}
	u.parent[rb] = ra
	u.size[ra] += u.size[rb]
	return ra
}
