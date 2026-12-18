// Package term detects whether a BBS caller can speak ANSI and how wide
// the screen is. Detection uses a Cursor Position Report. A terminal that
// does not answer in time is treated as plain ASCII.
package term

import (
	"io"
	"time"
)

// Mode is the editing and output style chosen for one call.
type Mode int

const (
	// Plain is a dumb terminal. The door writes ASCII and CRLF only.
	Plain Mode = iota
	// ANSI means the caller answered a Cursor Position Report.
	ANSI
)

func (m Mode) String() string {
	if m == ANSI {
		return "ansi"
	}
	return "plain"
}

// DefaultTimeout is how long Probe waits for a CPR reply.
const DefaultTimeout = 500 * time.Millisecond

// Size is the result of one probe.
type Size struct {
	Mode Mode
	Rows int
	Cols int
}

// ProbeQuery is the byte sequence sent to ask for the screen size.
// Save cursor, jump to the bottom-right corner, request a Cursor
// Position Report, then restore the cursor.
const ProbeQuery = "\x1b7\x1b[999;999H\x1b[6n\x1b8"

const (
	minCols = 20
	maxCols = 999
	minRows = 1
	maxRows = 999
)

// Probe writes the CPR query to out and waits up to timeout for a reply
// on in. A valid reply with at least 20 columns selects ANSI mode and
// reports that size. Silence, a short timeout, or a nonsense reply
// selects Plain mode with Rows and Cols left at 0.
//
// in must be the only reader of the caller's stdin. Bytes that are not
// part of the CPR stay buffered on in for the line editor. Probe does
// not start a second reader, so a timeout cannot steal the next key.
func Probe(in *Input, out io.Writer, timeout time.Duration) Size {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if out != nil {
		_, _ = io.WriteString(out, ProbeQuery)
	}
	if in == nil {
		return Size{Mode: Plain}
	}
	deadline := time.Now().Add(timeout)
	for {
		rows, cols, start, end, found, complete := findCPR(in.Peek())
		if found && complete {
			in.Drop(start, end)
			if validSize(rows, cols) {
				return Size{Mode: ANSI, Rows: rows, Cols: cols}
			}
			// A CPR-shaped reply with impossible numbers is not a size.
			// Keep waiting in case a real report follows before timeout.
		}
		if in.Finished() {
			// One last look in case the report arrived with EOF.
			rows, cols, start, end, found, complete := findCPR(in.Peek())
			if found && complete {
				in.Drop(start, end)
				if validSize(rows, cols) {
					return Size{Mode: ANSI, Rows: rows, Cols: cols}
				}
			}
			return Size{Mode: Plain}
		}
		remain := time.Until(deadline)
		if remain <= 0 {
			return Size{Mode: Plain}
		}
		if !in.Wait(remain) {
			return Size{Mode: Plain}
		}
	}
}

func validSize(rows, cols int) bool {
	return rows >= minRows && rows <= maxRows && cols >= minCols && cols <= maxCols
}
