package main

import (
	"errors"
	"io"
	"strings"
	"testing"
)

func TestOpenCodeEventLinesSkipOnlyOversizedLines(t *testing.T) {
	for _, ending := range []string{"\n", "\r\n"} {
		input := "first" + ending + strings.Repeat("x", maxOpenCodeEventLineBytes+100) + ending + "data: {\"type\":\"next\"}" + ending + "last"
		scan := newOpenCodeEventLines(strings.NewReader(input))
		var got []string
		for scan.Scan() {
			got = append(got, scan.Text())
			if cap(scan.line) > maxOpenCodeEventLineBytes {
				t.Fatal("line exceeded its memory bound")
			}
		}
		if scan.Err() != nil || strings.Join(got, "|") != "first|data: {\"type\":\"next\"}|last" {
			t.Fatalf("remaining lines=%q error=%v", got, scan.Err())
		}
	}
}

func TestOpenCodeEventLinesReportTransportFailure(t *testing.T) {
	failure := errors.New("fixture transport stopped")
	scan := newOpenCodeEventLines(io.MultiReader(strings.NewReader("data: {}\n\npartial"), failingEventReader{failure}))
	var got []string
	for scan.Scan() {
		got = append(got, scan.Text())
	}
	if !errors.Is(scan.Err(), failure) || strings.Join(got, "|") != "data: {}|" {
		t.Fatalf("lines=%q error=%v", got, scan.Err())
	}
}

type failingEventReader struct{ err error }

func (r failingEventReader) Read([]byte) (int, error) { return 0, r.err }
