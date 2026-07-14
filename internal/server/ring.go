package server

import "sync"

// ringBuffer keeps the most recent max bytes written to it. It satisfies
// io.Writer so it can be wired directly to a command's stdout/stderr.
type ringBuffer struct {
	mu  sync.Mutex
	buf []byte
	max int
}

func newRing(max int) *ringBuffer { return &ringBuffer{max: max} }

func (r *ringBuffer) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.buf = append(r.buf, p...)
	if len(r.buf) > r.max {
		r.buf = r.buf[len(r.buf)-r.max:]
	}
	return len(p), nil
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.buf)
}
