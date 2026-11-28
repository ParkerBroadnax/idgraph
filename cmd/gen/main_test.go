package main

import (
	"bytes"
	"strings"
	"testing"
)

const salt = "test-salt-0123456789abcdef"

func TestRun(t *testing.T) {
	var buf bytes.Buffer
	if err := run([]string{"-n", "10", "-seed", "5"}, salt, &buf); err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(buf.String(), "\n"); got != 10 {
		t.Fatalf("got %d lines, want 10", got)
	}
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		name string
		args []string
		salt string
	}{
		{"missing salt", []string{"-n", "1"}, ""},
		{"short salt", []string{"-n", "1"}, "short"},
		{"bad n", []string{"-n", "0"}, salt},
		{"bad flag", []string{"-nope"}, salt},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := run(tt.args, tt.salt, &bytes.Buffer{}); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestRunWritesFile(t *testing.T) {
	path := t.TempDir() + "/out.jsonl"
	if err := run([]string{"-n", "3", "-out", path}, salt, &bytes.Buffer{}); err != nil {
		t.Fatal(err)
	}
}
