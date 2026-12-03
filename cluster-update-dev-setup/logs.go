package main

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// RunInfo summarises a run for the UI.
type RunInfo struct {
	Name  string `json:"name"`
	Done  bool   `json:"done"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

func runInfo(run *Run, done bool, err error) RunInfo {
	info := RunInfo{Name: run.Name, Done: done, OK: done && err == nil}
	if err != nil {
		info.Error = err.Error()
	}
	return info
}

// handleRun returns the current run summary, or null if nothing ran yet.
func (a *App) handleRun(w http.ResponseWriter, r *http.Request) {
	run := a.runner.Current()
	if run == nil {
		writeJSON(w, nil)
		return
	}
	_, done, err, _ := run.Since(0)
	writeJSON(w, runInfo(run, done, err))
}

// handleRunLogs streams the current run's log as Server-Sent Events,
// ending with a "done" event that carries the RunInfo.
func (a *App) handleRunLogs(w http.ResponseWriter, r *http.Request) {
	run := a.runner.Current()
	if run == nil {
		http.Error(w, "no run yet", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	flusher := w.(http.Flusher)

	from := 0
	for {
		lines, done, err, changed := run.Since(from)
		for _, line := range lines {
			fmt.Fprintf(w, "data: %s\n\n", line)
		}
		from += len(lines)
		if done {
			info, _ := json.Marshal(runInfo(run, done, err))
			fmt.Fprintf(w, "event: done\ndata: %s\n\n", info)
			flusher.Flush()
			return
		}
		flusher.Flush()
		select {
		case <-changed:
		case <-r.Context().Done():
			return
		}
	}
}
