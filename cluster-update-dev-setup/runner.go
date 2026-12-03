package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"regexp"
	"sync"
)

// ErrBusy is returned when a task is started while another is running.
var ErrBusy = errors.New("another step is still running")

var ansi = regexp.MustCompile(`\x1b\[[0-9;]*m`)

// Task is a long-running step that writes its progress to log.
type Task func(ctx context.Context, log io.Writer) error

// Runner executes one task at a time and keeps the log of the latest one.
type Runner struct {
	mu  sync.Mutex
	run *Run
}

// Start launches task in the background unless another task is running.
func (r *Runner) Start(name string, task Task) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.run != nil && !r.run.Done() {
		return ErrBusy
	}
	run := &Run{Name: name, changed: make(chan struct{})}
	r.run = run
	go func() { run.finish(task(context.Background(), run)) }()
	return nil
}

// Current returns the running or most recent run, or nil.
func (r *Runner) Current() *Run {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.run
}

// Run is the log and outcome of one task. It implements io.Writer.
type Run struct {
	Name    string
	mu      sync.Mutex
	lines   []string
	partial []byte
	done    bool
	err     error
	changed chan struct{}
}

// Write splits p into lines, stripping terminal colour codes.
func (r *Run) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.partial = append(r.partial, p...)
	for {
		i := bytes.IndexByte(r.partial, '\n')
		if i < 0 {
			break
		}
		r.lines = append(r.lines, ansi.ReplaceAllString(string(r.partial[:i]), ""))
		r.partial = r.partial[i+1:]
	}
	r.notify()
	return len(p), nil
}

func (r *Run) finish(err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.partial) > 0 {
		r.lines = append(r.lines, ansi.ReplaceAllString(string(r.partial), ""))
	}
	r.done, r.err = true, err
	r.notify()
}

func (r *Run) notify() {
	close(r.changed)
	r.changed = make(chan struct{})
}

// Done reports whether the task has finished.
func (r *Run) Done() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.done
}

// Since returns lines from index from onward, the outcome so far,
// and a channel that is closed on the next change.
func (r *Run) Since(from int) (lines []string, done bool, err error, changed <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.lines[from:]...), r.done, r.err, r.changed
}
