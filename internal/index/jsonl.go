package index

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
)

// errSkipLine is an oversized but newline-terminated record. The scanner
// consumes it so the next scan does not stick, and does not call fn.
var errSkipLine = errors.New("jsonl line skipped")

const maxJSONLLine = 10 * 1024 * 1024

// ScanJSONL calls fn for each newline-terminated line and returns the absolute
// file offset of the first unconsumed byte.
//
// Invariant: a complete line (ends with \n, including a malformed JSON line)
// is consumed even if fn ignores it. Only a trailing fragment with no newline
// is left unconsumed. The next incremental scan seeks there and rereads it
// after the writer finishes the record.
//
// This is one pass to the EOF this reader observes. Bytes appended after that
// EOF are the next scan's job.
func ScanJSONL(f *os.File, fn func(line []byte, at int64) error) (consumed int64, err error) {
	start, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return 0, err
	}
	r := bufio.NewReaderSize(f, 64*1024)
	var n int64
	for {
		raw, complete, err := readCompleteLine(r)
		if errors.Is(err, errSkipLine) && complete {
			n += int64(len(raw))
			continue
		}
		if complete {
			rec := raw[:len(raw)-1]
			if len(rec) > 0 && rec[len(rec)-1] == '\r' {
				rec = rec[:len(rec)-1]
			}
			if err := fn(rec, start+n); err != nil {
				return start + n, err
			}
			n += int64(len(raw))
			if err == io.EOF {
				return start + n, nil
			}
			continue
		}
		if err == io.EOF || err == nil {
			return start + n, nil
		}
		return start + n, err
	}
}

func readCompleteLine(r *bufio.Reader) (line []byte, complete bool, err error) {
	var buf []byte
	for {
		part, e := r.ReadSlice('\n')
		buf = append(buf, part...)
		if len(buf) > maxJSONLLine {
			return drainOversize(r, buf, e)
		}
		if len(part) > 0 && part[len(part)-1] == '\n' {
			return buf, true, e
		}
		if e == bufio.ErrBufferFull {
			continue
		}
		return buf, false, e
	}
}

func drainOversize(r *bufio.Reader, buf []byte, e error) ([]byte, bool, error) {
	n := len(buf)
	if n > 0 && buf[n-1] == '\n' {
		return dummyNL(n), true, errSkipLine
	}
	for e == bufio.ErrBufferFull {
		var part []byte
		part, e = r.ReadSlice('\n')
		n += len(part)
		if len(part) > 0 && part[len(part)-1] == '\n' {
			return dummyNL(n), true, errSkipLine
		}
	}
	return nil, false, fmt.Errorf("jsonl line exceeds %d bytes", maxJSONLLine)
}

func dummyNL(n int) []byte {
	out := make([]byte, n)
	out[n-1] = '\n'
	return out
}

// ResumeHeader reads the first record of a single-session transcript only
// on an incremental parse. A SectionReader leaves the append offset intact,
// including when a header-only checkpoint has no events to seed the parser.
func ResumeHeader(f *os.File) ([]byte, error) {
	offset, err := f.Seek(0, io.SeekCurrent)
	if err != nil || offset == 0 {
		return nil, PathFree(err)
	}
	r := bufio.NewReaderSize(io.NewSectionReader(f, 0, offset), 64*1024)
	for {
		line, complete, err := readCompleteLine(r)
		if errors.Is(err, errSkipLine) {
			continue
		}
		if err != nil && err != io.EOF {
			return nil, PathFree(err)
		}
		if !complete {
			return nil, nil
		}
		if len(bytes.TrimSpace(line)) > 0 {
			return line, nil
		}
	}
}
