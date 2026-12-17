package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

// span is one line of a trace (format v1, docs/reference/tracing.md "Tracing a run").
type span struct {
	ID      int64            `json:"id"`
	Parent  int64            `json:"parent"`
	Name    string           `json:"name"`
	Kind    string           `json:"kind"`
	Start   int64            `json:"start_ns"`
	End     int64            `json:"end_ns"`
	Error   bool             `json:"error"`
	Open    bool             `json:"open"`
	WaitsOn []int64          `json:"waits_on"`
	Attrs   map[string]int64 `json:"attrs"`
}

// run is one emu process's spans: the lines after a header, up to the next header.
type run struct {
	source string // where the run's header is, for messages: "<file> run <k>"
	spans  []*span
}

// line is either a header ({"trace":1,...}) or a span; Trace is set only on a header.
type line struct {
	Trace *int `json:"trace"`
	span
}

// readRuns splits a trace file into its runs. name labels the runs in messages; it should not be a path.
func readRuns(r io.Reader, name string) ([]*run, error) {
	var runs []*run
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for n := 1; sc.Scan(); n++ {
		b := bytes.TrimSpace(sc.Bytes())
		if len(b) == 0 {
			continue
		}
		var l line
		if err := json.Unmarshal(b, &l); err != nil {
			return nil, fmt.Errorf("%s:%d: %w", name, n, err)
		}
		switch {
		case l.Trace != nil && *l.Trace != 1:
			return nil, fmt.Errorf("%s:%d: trace format %d; this report reads format 1", name, n, *l.Trace)
		case l.Trace != nil:
			runs = append(runs, &run{source: fmt.Sprintf("%s run %d", name, len(runs)+1)})
		case len(runs) == 0:
			return nil, fmt.Errorf("%s:%d: a span before the first header", name, n)
		default:
			s := l.span
			runs[len(runs)-1].spans = append(runs[len(runs)-1].spans, &s)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return runs, nil
}
