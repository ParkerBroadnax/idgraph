package graph

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/parkerbroadnax/idgraph/internal/ident"
)

// Record is one line of ingest input: identifiers observed together.
//
// HouseholdID is the generator's ground-truth label. The graph never reads
// it; only Evaluator uses it, to score how well the graph rebuilt the true
// households. Real ingest data wouldn't have it. Other fields in the line
// (such as segments) are ignored here and belong to the segment store.
type Record struct {
	HouseholdID string         `json:"household_id"`
	Identifiers []ident.Hashed `json:"identifiers"`
}

// maxLine limits a single JSONL line. A generator line is under 1 KiB; the
// limit just stops one corrupt line from using unbounded memory.
const maxLine = 1 << 20

// ReadJSONL streams records from r and calls fn for each one. Blank lines
// are skipped. Errors include the 1-based line number, so a bad record in
// a million-line file can be found.
func ReadJSONL(r io.Reader, fn func(Record) error) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), maxLine)
	line := 0
	for sc.Scan() {
		line++
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		var rec Record
		if err := json.Unmarshal(b, &rec); err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
		if err := fn(rec); err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("line %d: %w", line+1, err)
	}
	return nil
}

// Ingest adds every record in r to b.
func Ingest(r io.Reader, b *Builder) error {
	return ReadJSONL(r, func(rec Record) error { return b.Add(rec.Identifiers) })
}
