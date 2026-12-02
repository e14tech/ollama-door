package main

import (
	"io"
	"strings"
	"sync"
	"time"

	"github.com/e14tech/ollama-door/internal/ollama"
)

// thinkCtrl is how this session sends Ollama's think field.
// send nil means leave the field out for the rest of the call.
type thinkCtrl struct {
	mu     sync.Mutex
	send   *bool
	logged bool
}

func newThinkCtrl(on bool) *thinkCtrl {
	v := on
	return &thinkCtrl{send: &v}
}

func (t *thinkCtrl) on() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.send != nil && *t.send
}

func (t *thinkCtrl) apply(req *ollama.ChatRequest) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.send == nil {
		return
	}
	v := *t.send
	req.Think = &v
}

// fallback turns think off for the rest of the session.
// It reports whether this is the first time, so the log line is once.
func (t *thinkCtrl) fallback() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.send == nil {
		return false
	}
	t.send = nil
	if t.logged {
		return false
	}
	t.logged = true
	return true
}

func (s session) thinkClock() (<-chan time.Time, func()) {
	if s.thinkTick != nil {
		return s.thinkTick, func() {}
	}
	tk := time.NewTicker(500 * time.Millisecond)
	return tk.C, tk.Stop
}

// thinkFrames is the wait row. It starts as "Thinking" and then cycles
// one dot, two dots, three dots, and back to no dots. The longest frame
// fits on a 40-column screen with the last column left empty.
var thinkFrames = []string{"Thinking", "Thinking.", "Thinking..", "Thinking..."}

// thinkAnim rewrites one row while the model thinks. Stop joins the
// goroutine and erases that row before the caller writes anything else.
type thinkAnim struct {
	once sync.Once
	stop chan struct{}
	done chan struct{}
}

func startThinkAnim(out io.Writer, ticks <-chan time.Time, width int) *thinkAnim {
	a := &thinkAnim{stop: make(chan struct{}), done: make(chan struct{})}
	limit := width - 1
	if limit < 1 {
		limit = 1
	}
	go func() {
		defer close(a.done)
		shown := ""
		paint := func(s string) {
			if len(s) > limit {
				s = s[:limit]
			}
			pad := ""
			if len(shown) > len(s) {
				pad = strings.Repeat(" ", len(shown)-len(s))
			}
			io.WriteString(out, "\r"+s+pad)
			shown = s
		}
		n := 0
		paint(thinkFrames[0])
		if ticks == nil {
			ticks = make(chan time.Time)
		}
		for {
			select {
			case <-a.stop:
				io.WriteString(out, "\r"+strings.Repeat(" ", len(shown))+"\r")
				return
			case <-ticks:
				n = (n + 1) % len(thinkFrames)
				paint(thinkFrames[n])
			}
		}
	}()
	return a
}

// Stop erases the wait row and waits until that write has finished.
func (a *thinkAnim) Stop() {
	if a == nil {
		return
	}
	a.once.Do(func() { close(a.stop) })
	<-a.done
}
