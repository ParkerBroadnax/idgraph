package graph

import "testing"

func TestUnionFind(t *testing.T) {
	tests := []struct {
		name   string
		n      int
		unions [][2]int32
		same   [][2]int32
		diff   [][2]int32
		sets   int
	}{
		{name: "singletons", n: 3, diff: [][2]int32{{0, 1}, {1, 2}}, sets: 3},
		{name: "direct", n: 2, unions: [][2]int32{{0, 1}}, same: [][2]int32{{0, 1}}, sets: 1},
		{
			name:   "transitive chain",
			n:      5,
			unions: [][2]int32{{0, 1}, {1, 2}, {2, 3}},
			same:   [][2]int32{{0, 3}, {3, 0}, {1, 3}},
			diff:   [][2]int32{{0, 4}},
			sets:   2,
		},
		{
			name:   "idempotent and self unions",
			n:      3,
			unions: [][2]int32{{0, 1}, {1, 0}, {0, 1}, {2, 2}},
			same:   [][2]int32{{0, 1}},
			diff:   [][2]int32{{1, 2}},
			sets:   2,
		},
		{
			name:   "two sets joined later",
			n:      6,
			unions: [][2]int32{{0, 1}, {1, 2}, {3, 4}, {4, 5}, {2, 5}},
			same:   [][2]int32{{0, 3}},
			sets:   1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var u unionFind
			for range tt.n {
				u.add()
			}
			for _, p := range tt.unions {
				u.union(p[0], p[1])
			}
			for _, p := range tt.same {
				if u.find(p[0]) != u.find(p[1]) {
					t.Errorf("%d and %d should be in the same set", p[0], p[1])
				}
			}
			for _, p := range tt.diff {
				if u.find(p[0]) == u.find(p[1]) {
					t.Errorf("%d and %d should be in different sets", p[0], p[1])
				}
			}
			roots := map[int32]int32{}
			for i := range int32(tt.n) { //nolint:gosec // small test sizes
				roots[u.find(i)]++
			}
			if len(roots) != tt.sets {
				t.Errorf("got %d sets, want %d", len(roots), tt.sets)
			}
			for r, members := range roots {
				if u.size[r] != members {
					t.Errorf("root %d: size %d, but %d members", r, u.size[r], members)
				}
			}
		})
	}
}

// TestUnionFindShallow checks union by size: even a worst-case union order
// (a long chain, always joining the next singleton) keeps trees shallow.
func TestUnionFindShallow(t *testing.T) {
	const n = 1 << 16
	var u unionFind
	for range n {
		u.add()
	}
	for i := int32(1); i < n; i++ {
		u.union(i-1, i)
	}
	maxDepth := 0
	for i := range int32(n) {
		d := 0
		for x := i; u.parent[x] != x; x = u.parent[x] {
			d++
		}
		maxDepth = max(maxDepth, d)
	}
	if maxDepth > 16 { // log2(n)
		t.Fatalf("max depth %d > log2(n)", maxDepth)
	}
}
