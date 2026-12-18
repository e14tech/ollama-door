// Package lineedit reads one line from a BBS door's stdin.
//
// A door has no local terminal echo and no line discipline. The caller
// sees nothing unless we write it back, and Enter arrives as CR, not LF.
// Some programs send CRLF, LFCR, or CR followed by a NUL. Those are one
// Enter, not a blank extra line.
//
// When Width is set, the editor wraps echoed input itself and ends each
// full row with CRLF. ANSI mode can move the cursor with left and right
// arrows and can backspace across a wrapped row. Plain mode stays on
// backspace, space, backspace, and never writes an escape byte.
package lineedit

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/e14tech/ollama-door/internal/wrap"
)

// DefaultMax is the character cap when Options.Max is left at 0.
const DefaultMax = 500

// Options controls echo, the length cap, wrapping, and ANSI editing.
type Options struct {
	// Echo writes each accepted key back to out. Turn this off when a
	// real terminal is already echoing, or the caller sees every letter twice.
	Echo bool
	// Max is how many characters one line may hold. Zero means DefaultMax.
	// Extra printable characters are dropped. When Echo is on, each dropped
	// character beeps (ASCII BEL).
	Max int
	// Width is the screen size in columns. Zero means do not wrap, which
	// keeps a raw echo path unchanged. A positive width wraps at
	// wrap.Columns(Width), one column short of the screen.
	Width int
	// ANSI enables cursor movement, wrap-aware backspace, and left/right
	// arrows. False keeps plain ASCII echo with no escape sequences.
	ANSI bool
	// Prompt is the text already written in front of the line, usually "> ".
	// Wrapping counts those columns. Empty means the line starts at column 0.
	Prompt string
}

// Reader pulls bytes from in and returns a finished line at a time.
type Reader struct {
	in     *bufio.Reader
	out    io.Writer
	echo   bool
	max    int
	width  int
	ansi   bool
	prompt string
	line   []byte
	pos    int
	// drop remembers that the previous byte was Enter, so the next byte
	// can be the other half of the same key (LF after CR, CR after LF,
	// or NUL after CR). It is not a peek: peeking would wait for another
	// key and Enter would look dead.
	drop byte
	// curRow is the cursor row relative to the prompt row.
	curRow int
	// drawnRows is the last row index that paint or wrap has used.
	drawnRows int
}

const (
	dropNone byte = 0
	dropCR   byte = '\r'
	dropLF   byte = '\n'
)

// New starts a reader. out may be nil when Echo is false.
func New(in io.Reader, out io.Writer, opt Options) *Reader {
	max := opt.Max
	if max <= 0 {
		max = DefaultMax
	}
	if out == nil {
		out = io.Discard
	}
	return &Reader{
		in:     bufio.NewReader(in),
		out:    out,
		echo:   opt.Echo,
		max:    max,
		width:  opt.Width,
		ansi:   opt.ANSI,
		prompt: opt.Prompt,
	}
}

// Next returns the next finished line.
// An empty line and a nil error means the caller pressed Enter on a blank row.
// io.EOF means the stream ended. A partial line with no Enter is returned
// together with io.EOF. Any other error is a read or echo failure.
func (r *Reader) Next() (string, error) {
	r.line = r.line[:0]
	r.pos = 0
	r.curRow = 0
	r.drawnRows = 0
	for {
		b, err := r.in.ReadByte()
		if err != nil {
			if errors.Is(err, io.EOF) {
				if len(r.line) > 0 {
					return r.take(), io.EOF
				}
				return "", io.EOF
			}
			return "", err
		}
		if r.drop != 0 {
			drop := r.drop
			r.drop = dropNone
			if drop == dropLF && (b == '\n' || b == 0) {
				continue
			}
			if drop == dropCR && b == '\r' {
				continue
			}
		}
		switch b {
		case '\r', '\n':
			if b == '\r' {
				r.drop = dropLF
			} else {
				r.drop = dropCR
			}
			if err := r.finishLine(); err != nil {
				return "", err
			}
			return r.take(), nil
		case 0x08, 0x7F:
			if err := r.backspace(); err != nil {
				return "", err
			}
		case 0x15: // Ctrl-U, clear the line
			if err := r.clearLine(); err != nil {
				return "", err
			}
		case 0x03, 0x04: // Ctrl-C or Ctrl-D on an empty line quits
			if len(r.line) == 0 {
				if err := r.echoBytes([]byte("\r\n")); err != nil {
					return "", err
				}
				return "quit", nil
			}
		case 0x1b:
			if err := r.handleESC(); err != nil {
				return r.end(err)
			}
		case 0xff:
			if err := r.swallowIAC(); err != nil {
				return r.end(err)
			}
		default:
			if b < 0x20 || b > 0x7e {
				continue
			}
			if len(r.line) >= r.max {
				if err := r.echoBytes([]byte{0x07}); err != nil {
					return "", err
				}
				continue
			}
			if err := r.insert(b); err != nil {
				return "", err
			}
		}
	}
}

func (r *Reader) end(err error) (string, error) {
	if errors.Is(err, io.EOF) && len(r.line) > 0 {
		return r.take(), io.EOF
	}
	return "", err
}

func (r *Reader) take() string {
	s := string(r.line)
	r.line = r.line[:0]
	r.pos = 0
	return s
}

func (r *Reader) echoBytes(p []byte) error {
	if !r.echo || len(p) == 0 {
		return nil
	}
	_, err := r.out.Write(p)
	return err
}

func (r *Reader) usable() int {
	if r.width <= 0 {
		return 0
	}
	return wrap.Columns(r.width)
}

// layout maps an edit index to a row and column. Row 0 is the prompt row.
func (r *Reader) layout(pos int) (row, col int) {
	idx := len(r.prompt) + pos
	u := r.usable()
	if u <= 0 {
		return 0, idx
	}
	return idx / u, idx % u
}

func (r *Reader) insert(b byte) error {
	atEnd := r.pos == len(r.line)
	r.line = append(r.line, 0)
	copy(r.line[r.pos+1:], r.line[r.pos:])
	r.line[r.pos] = b
	r.pos++
	if !r.echo {
		return nil
	}
	if r.ansi && !atEnd {
		return r.paint()
	}
	return r.echoAppend(b)
}

func (r *Reader) echoAppend(b byte) error {
	if err := r.echoBytes([]byte{b}); err != nil {
		return err
	}
	row, col := r.layout(r.pos)
	if r.usable() > 0 && col == 0 && r.pos > 0 {
		if err := r.echoBytes([]byte("\r\n")); err != nil {
			return err
		}
	}
	r.curRow = row
	if row > r.drawnRows {
		r.drawnRows = row
	}
	return nil
}

func (r *Reader) backspace() error {
	if r.pos == 0 {
		return nil
	}
	atEnd := r.pos == len(r.line)
	oldRow, _ := r.layout(r.pos)
	r.line = append(r.line[:r.pos-1], r.line[r.pos:]...)
	r.pos--
	if !r.echo {
		return nil
	}
	if r.ansi {
		if atEnd {
			return r.ansiBackspaceEnd(oldRow)
		}
		return r.paint()
	}
	return r.asciiBackspace(atEnd, oldRow)
}

func (r *Reader) ansiBackspaceEnd(oldRow int) error {
	newRow, newCol := r.layout(r.pos)
	if oldRow == newRow {
		r.curRow = newRow
		return r.echoBytes([]byte("\b \b"))
	}
	// The deleted character sat at the end of the previous row. Climb
	// back, move to that column, erase it, and leave the cursor there.
	var buf bytes.Buffer
	buf.WriteString("\x1b[A")
	if newCol > 0 {
		fmt.Fprintf(&buf, "\x1b[%dC", newCol)
	}
	buf.WriteString(" \b")
	r.curRow = newRow
	return r.echoBytes(buf.Bytes())
}

func (r *Reader) asciiBackspace(atEnd bool, oldRow int) error {
	if r.usable() == 0 || !atEnd {
		return r.echoBytes([]byte("\b \b"))
	}
	newRow, newCol := r.layout(r.pos)
	if oldRow == newRow {
		r.curRow = newRow
		return r.echoBytes([]byte("\b \b"))
	}
	// Plain terminals cannot climb a row. Rewrite the row we landed on
	// with CR, which at least keeps that row honest.
	var buf bytes.Buffer
	buf.WriteByte('\r')
	u := r.usable()
	startIdx := newRow * u
	endIdx := len(r.prompt) + r.pos
	text := r.prompt + string(r.line[:r.pos])
	if startIdx < len(text) {
		buf.WriteString(text[startIdx:endIdx])
	}
	buf.WriteByte(' ')
	buf.WriteByte('\r')
	if startIdx < len(text) {
		buf.WriteString(text[startIdx:endIdx])
	}
	r.curRow = newRow
	_ = newCol
	return r.echoBytes(buf.Bytes())
}

func (r *Reader) clearLine() error {
	if len(r.line) == 0 {
		return nil
	}
	if !r.echo {
		r.line = r.line[:0]
		r.pos = 0
		return nil
	}
	if r.ansi {
		r.line = r.line[:0]
		r.pos = 0
		return r.paint()
	}
	if r.usable() > 0 && r.drawnRows > 0 {
		r.line = r.line[:0]
		r.pos = 0
		return r.asciiClear()
	}
	n := len(r.line)
	r.line = r.line[:0]
	r.pos = 0
	return r.echoBytes(bytes.Repeat([]byte("\b \b"), n))
}

func (r *Reader) asciiClear() error {
	var buf bytes.Buffer
	buf.WriteByte('\r')
	u := r.usable()
	if u < 1 {
		u = 80
	}
	buf.WriteString(strings.Repeat(" ", u))
	buf.WriteByte('\r')
	buf.WriteString(r.prompt)
	r.curRow = 0
	r.drawnRows = 0
	return r.echoBytes(buf.Bytes())
}

func (r *Reader) finishLine() error {
	if r.echo && r.ansi && r.pos != len(r.line) {
		if err := r.gotoPos(len(r.line)); err != nil {
			return err
		}
	}
	return r.echoBytes([]byte("\r\n"))
}

func (r *Reader) handleESC() error {
	b, err := r.in.ReadByte()
	if err != nil {
		return err
	}
	if b != '[' && b != 'O' {
		return nil
	}
	if b == 'O' {
		c, err := r.in.ReadByte()
		if err != nil {
			return err
		}
		return r.arrow(c)
	}
	var seq []byte
	for {
		c, err := r.in.ReadByte()
		if err != nil {
			return err
		}
		seq = append(seq, c)
		if c >= 0x40 && c <= 0x7e {
			if len(seq) == 1 {
				return r.arrow(c)
			}
			return nil
		}
	}
}

func (r *Reader) arrow(c byte) error {
	if !r.ansi {
		return nil
	}
	switch c {
	case 'D':
		return r.moveLeft()
	case 'C':
		return r.moveRight()
	default:
		return nil
	}
}

func (r *Reader) moveLeft() error {
	if r.pos == 0 {
		return nil
	}
	r.pos--
	if !r.echo {
		return nil
	}
	return r.gotoPos(r.pos)
}

func (r *Reader) moveRight() error {
	if r.pos >= len(r.line) {
		return nil
	}
	r.pos++
	if !r.echo {
		return nil
	}
	return r.gotoPos(r.pos)
}

func (r *Reader) gotoPos(pos int) error {
	wantRow, wantCol := r.layout(pos)
	var buf bytes.Buffer
	switch {
	case wantRow < r.curRow:
		fmt.Fprintf(&buf, "\x1b[%dA", r.curRow-wantRow)
	case wantRow > r.curRow:
		fmt.Fprintf(&buf, "\x1b[%dB", wantRow-r.curRow)
	}
	buf.WriteByte('\r')
	if wantCol > 0 {
		fmt.Fprintf(&buf, "\x1b[%dC", wantCol)
	}
	r.curRow = wantRow
	r.pos = pos
	return r.echoBytes(buf.Bytes())
}

// paint redraws the prompt and the edit buffer, then restores the cursor.
func (r *Reader) paint() error {
	var buf bytes.Buffer
	if r.curRow > 0 {
		fmt.Fprintf(&buf, "\x1b[%dA", r.curRow)
	}
	buf.WriteByte('\r')
	text := r.prompt + string(r.line)
	u := r.usable()
	row, col := 0, 0
	for i := 0; i < len(text); i++ {
		buf.WriteByte(text[i])
		col++
		if u > 0 && col == u {
			buf.WriteString("\r\n")
			row++
			col = 0
		}
	}
	buf.WriteString("\x1b[K")
	for extra := row; extra < r.drawnRows; extra++ {
		buf.WriteString("\r\n\x1b[K")
		row++
	}
	endRow, _ := r.layout(len(r.line))
	r.drawnRows = endRow
	r.curRow = endRow
	if col == 0 && len(text) > 0 && u > 0 && len(text)%u == 0 {
		// The last character filled a row and we already emitted CRLF.
		r.curRow = endRow
	}
	if err := r.echoBytes(buf.Bytes()); err != nil {
		return err
	}
	return r.gotoPos(r.pos)
}

func (r *Reader) swallowIAC() error {
	cmd, err := r.in.ReadByte()
	if err != nil {
		return err
	}
	switch cmd {
	case 0xff:
		return nil
	case 0xfa: // SB ... IAC SE
		for {
			b, err := r.in.ReadByte()
			if err != nil {
				return err
			}
			if b != 0xff {
				continue
			}
			b, err = r.in.ReadByte()
			if err != nil {
				return err
			}
			if b == 0xf0 { // SE
				return nil
			}
		}
	case 0xfb, 0xfc, 0xfd, 0xfe: // WILL WONT DO DONT, plus one option byte
		_, err = r.in.ReadByte()
		return err
	default:
		return nil
	}
}
