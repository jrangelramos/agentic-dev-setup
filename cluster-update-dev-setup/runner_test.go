package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
)

func TestRunnerCollectsLinesAndOutcome(t *testing.T) {
	var r Runner
	release := make(chan struct{})
	task := func(_ context.Context, log io.Writer) error {
		fmt.Fprint(log, "\x1b[0;32mone\x1b[0m\ntw")
		<-release
		fmt.Fprint(log, "o\nthree")
		return errors.New("boom")
	}
	if err := r.Start("t", task); err != nil {
		t.Fatal(err)
	}
	if err := r.Start("again", task); !errors.Is(err, ErrBusy) {
		t.Fatalf("want ErrBusy, got %v", err)
	}
	close(release)

	run := r.Current()
	for {
		lines, done, err, changed := run.Since(0)
		if done {
			if want := []string{"one", "two", "three"}; !slices.Equal(lines, want) {
				t.Fatalf("lines = %q, want %q", lines, want)
			}
			if err == nil || err.Error() != "boom" {
				t.Fatalf("err = %v", err)
			}
			return
		}
		<-changed
	}
}
