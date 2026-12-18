package term

import (
	"io"
	"sync"
	"time"
)

// Input is the single reader of a caller's stdin.
//
// A pump goroutine copies bytes into a buffer. Probe and the line editor
// both read from that buffer, so a CPR timeout cannot leave a second
// Read blocked on stdin and swallow the next key. Close is not required:
// the pump exits when the underlying reader returns EOF or an error,
// which is what the BBS does when the carrier drops.
type Input struct {
	r      io.Reader
	mu     sync.Mutex
	buf    []byte
	err    error
	notify chan struct{}
	done   chan struct{}
}

// NewInput starts the pump. r is typically os.Stdin or a test fake.
func NewInput(r io.Reader) *Input {
	in := &Input{
		r:      r,
		notify: make(chan struct{}, 1),
		done:   make(chan struct{}),
	}
	go in.pump()
	return in
}

func (in *Input) pump() {
	defer close(in.done)
	tmp := make([]byte, 256)
	for {
		n, err := in.r.Read(tmp)
		in.mu.Lock()
		if n > 0 {
			in.buf = append(in.buf, tmp[:n]...)
		}
		if err != nil {
			in.err = err
		}
		in.mu.Unlock()
		in.wake()
		if err != nil {
			return
		}
	}
}

func (in *Input) wake() {
	select {
	case in.notify <- struct{}{}:
	default:
	}
}

// Peek returns a copy of the unread bytes. The pump may append more
// after Peek returns.
func (in *Input) Peek() []byte {
	in.mu.Lock()
	defer in.mu.Unlock()
	out := make([]byte, len(in.buf))
	copy(out, in.buf)
	return out
}

// Drop removes buf[start:end] and keeps the bytes around that slice.
func (in *Input) Drop(start, end int) {
	in.mu.Lock()
	defer in.mu.Unlock()
	if start < 0 {
		start = 0
	}
	if end > len(in.buf) {
		end = len(in.buf)
	}
	if start >= end {
		return
	}
	in.buf = append(in.buf[:start], in.buf[end:]...)
}

// Wait blocks until new bytes arrive, the stream ends, or d passes.
// It reports whether the caller should look at the buffer again.
func (in *Input) Wait(d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-in.notify:
		return true
	case <-in.done:
		return true
	case <-timer.C:
		return false
	}
}

// Read implements io.Reader from the pump buffer.
func (in *Input) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	for {
		in.mu.Lock()
		if len(in.buf) > 0 {
			n := copy(p, in.buf)
			in.buf = in.buf[n:]
			in.mu.Unlock()
			return n, nil
		}
		err := in.err
		in.mu.Unlock()
		if err != nil {
			return 0, err
		}
		select {
		case <-in.notify:
		case <-in.done:
			// The pump stored err before closing done. Loop once more
			// so leftover bytes are returned before the error.
		}
	}
}

// Done is closed when the pump has finished.
func (in *Input) Done() <-chan struct{} {
	return in.done
}

// Finished reports whether the underlying reader has returned.
func (in *Input) Finished() bool {
	select {
	case <-in.done:
		return true
	default:
		return false
	}
}
