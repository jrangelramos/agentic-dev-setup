package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func scriptsDir() string {
	if dir := os.Getenv("SCRIPTS_DIR"); dir != "" {
		return dir
	}
	return ".."
}

// scriptTask runs a repo script with extra env vars, sending its output to the log.
func scriptTask(script string, env []string, args ...string) Task {
	return func(ctx context.Context, log io.Writer) error {
		path := filepath.Join(scriptsDir(), script)
		cmd := exec.CommandContext(ctx, "bash", append([]string{path}, args...)...)
		cmd.Env = append(os.Environ(), env...)
		cmd.Stdout, cmd.Stderr = log, log
		return cmd.Run()
	}
}

// startTask starts task and replies 202, or 409 if another step is running.
func (a *App) startTask(w http.ResponseWriter, name string, task Task) bool {
	if err := a.runner.Start(name, task); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return false
	}
	w.WriteHeader(http.StatusAccepted)
	return true
}

// handleOperator installs the agentic operator, then restarts the CVO.
func (a *App) handleOperator(w http.ResponseWriter, r *http.Request) {
	install := scriptTask("install-agentic-operator.sh", []string{"SKIP_BUILD=1"})
	restart := a.cvoClient().Restart
	a.startTask(w, "Install operator", func(ctx context.Context, log io.Writer) error {
		if err := install(ctx, log); err != nil {
			return err
		}
		fmt.Fprintln(log, "\n=> Restarting the CVO...")
		return restart(ctx, log)
	})
}

// llmFields lists, per provider flag of configure-llm.sh, the env vars the form may set.
var llmFields = map[string][]string{
	"openai":           {"OPENAI_API_KEY", "OPENAI_MODEL"},
	"anthropic":        {"ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_MODEL"},
	"vertex-anthropic": {"VERTEX_PROJECT", "VERTEX_REGION", "VERTEX_MODEL"},
}

// handleLLM runs configure-llm.sh with the form values. Vertex credentials
// arrive as an uploaded file, stored in a temp file for the run only.
func (a *App) handleLLM(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	provider := r.FormValue("provider")
	fields, ok := llmFields[provider]
	if !ok {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	var env []string
	for _, f := range fields {
		if v := strings.TrimSpace(r.FormValue(f)); v != "" {
			env = append(env, f+"="+v)
		}
	}
	name := "Configure LLM (" + provider + ")"
	if provider != "vertex-anthropic" {
		a.startTask(w, name, scriptTask("configure-llm.sh", env, "--"+provider))
		return
	}

	keyPath, err := saveUpload(r, "credentials")
	if err != nil {
		http.Error(w, "please upload the service account JSON file: "+err.Error(), http.StatusBadRequest)
		return
	}
	run := scriptTask("configure-llm.sh", append(env, "VERTEX_SA_KEY_PATH="+keyPath), "--"+provider)
	task := func(ctx context.Context, log io.Writer) error {
		defer os.Remove(keyPath)
		return run(ctx, log)
	}
	if !a.startTask(w, name, task) {
		os.Remove(keyPath)
	}
}

// saveUpload copies the uploaded form file to a private temp file and returns its path.
func saveUpload(r *http.Request, field string) (string, error) {
	src, _, err := r.FormFile(field)
	if err != nil {
		return "", err
	}
	defer src.Close()
	dst, err := os.CreateTemp("", "upload-*.json")
	if err != nil {
		return "", err
	}
	defer dst.Close()
	_, err = io.Copy(dst, src)
	return dst.Name(), err
}
