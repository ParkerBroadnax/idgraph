package main

import (
	"bytes"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var fixture = filepath.Join("..", "..", "internal", "graph", "testdata", "fixture.jsonl")

func TestRun(t *testing.T) {
	tests := []struct {
		args []string
		want []string
	}{
		{[]string{"-in", fixture}, []string{"max_ip_degree   1", "exact         4", "split         1"}},
		{[]string{"-in", fixture, "-max-ip-degree", "100"}, []string{"falsely merged 3"}},
	}
	for _, tt := range tests {
		var out bytes.Buffer
		if err := run(tt.args, &out); err != nil {
			t.Fatalf("run(%v): %v", tt.args, err)
		}
		for _, w := range tt.want {
			if !strings.Contains(out.String(), w) {
				t.Errorf("run(%v) output missing %q:\n%s", tt.args, w, out.String())
			}
		}
		// Privacy: the report is counts only, never digests.
		if regexp.MustCompile(`[0-9a-f]{16}`).Match(out.Bytes()) {
			t.Errorf("output contains something that looks like a digest:\n%s", out.String())
		}
	}
}

func TestRunErrors(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"-in", "does-not-exist.jsonl"},
		{"-in", fixture, "-max-ip-degree", "-1"},
	} {
		if err := run(args, &bytes.Buffer{}); err == nil {
			t.Errorf("run(%v) succeeded, want error", args)
		}
	}
}
