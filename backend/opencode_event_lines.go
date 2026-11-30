package main

import (
	"bufio"
	"bytes"
	"io"
	"log"
)

const maxOpenCodeEventLineBytes = 2 << 20

// Large input images and events from other sessions must not close the live
// response stream. Drain only the oversized line and keep the same memory bound.
type openCodeEventLines struct {
	reader  *bufio.Reader
	line    []byte
	err     error
	skipped bool
}

func newOpenCodeEventLines(source io.Reader) *openCodeEventLines {
	return &openCodeEventLines{reader: bufio.NewReader(source)}
}

func (s *openCodeEventLines) Scan() bool {
	s.line = nil
	for s.err == nil {
		line := []byte(nil)
		oversized := false
		for {
			fragment, err := s.reader.ReadSlice('\n')
			if !oversized {
				if len(line)+len(fragment) > maxOpenCodeEventLineBytes {
					oversized = true
					line = nil
				} else {
					if size := len(line) + len(fragment); size > cap(line) {
						capacity := min(max(size, 2*cap(line)), maxOpenCodeEventLineBytes)
						expanded := make([]byte, len(line), capacity)
						copy(expanded, line)
						line = expanded
					}
					line = append(line, fragment...)
				}
			}
			if err == bufio.ErrBufferFull {
				continue
			}
			s.err = err
			if oversized {
				if !s.skipped {
					log.Printf("[OPENCODE] Skipped an oversized streaming event; continuing with later events")
					s.skipped = true
				}
				break
			}
			if len(line) == 0 && err != nil {
				return false
			}
			if err != nil && err != io.EOF {
				return false
			}
			s.line = bytes.TrimSuffix(bytes.TrimSuffix(line, []byte("\n")), []byte("\r"))
			return true
		}
	}
	return false
}

func (s *openCodeEventLines) Text() string { return string(s.line) }

func (s *openCodeEventLines) Err() error {
	if s.err == io.EOF {
		return nil
	}
	return s.err
}
