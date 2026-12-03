package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
)

// RepoChoice selects whether a component is rebuilt, and from which ref.
type RepoChoice struct {
	Enabled bool   `json:"enabled"`
	PR      string `json:"pr"` // empty: default branch; digits: GitHub PR number
}

// BuildRequest is the "Build & install" form. The CVO is always rebuilt.
type BuildRequest struct {
	Skills RepoChoice `json:"skills"`
	Plugin RepoChoice `json:"plugin"`
	CVO    RepoChoice `json:"cvo"`
}

var prNumber = regexp.MustCompile(`^[0-9]+$`)

func (c RepoChoice) valid() bool { return c.PR == "" || prNumber.MatchString(c.PR) }

func (a *App) handleBuild(w http.ResponseWriter, r *http.Request) {
	var req BuildRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if !req.Skills.valid() || !req.Plugin.valid() || !req.CVO.valid() {
		http.Error(w, "PR must be a number", http.StatusBadRequest)
		return
	}
	a.startTask(w, "Build & install", func(ctx context.Context, log io.Writer) error {
		return a.buildAndInstall(ctx, log, req)
	})
}

// buildAndInstall clones the selected repos and runs install-skills.sh,
// install-cluster-update-console.sh and install-cvo.sh in that order, building
// images in the cluster. Unselected components reuse the current release's image.
func (a *App) buildAndInstall(ctx context.Context, log io.Writer, req BuildRequest) error {
	env := []string{"BUILD_IN_CLUSTER=1"}
	if !req.Skills.Enabled || !req.Plugin.Enabled {
		fmt.Fprintln(log, "=> Reading the current release's images for components that are not rebuilt...")
		report, err := a.cvoClient().Check(ctx)
		if err != nil {
			return err
		}
		if report.ImagesError != "" {
			return fmt.Errorf("read current release images: %s", report.ImagesError)
		}
		if !req.Skills.Enabled {
			if report.SkillsImage == "" {
				return fmt.Errorf("the current release has no agentic-skills image: select agentic-skills to build it")
			}
			env = append(env, "SKILLS_IMAGE="+report.SkillsImage)
		}
		if !req.Plugin.Enabled {
			if report.ConsolePluginImage == "" {
				return fmt.Errorf("the current release has no console plugin image: select cluster-update-console-plugin to build it")
			}
			env = append(env, "CONSOLE_PLUGIN_IMAGE="+report.ConsolePluginImage)
		}
	}

	work, err := os.MkdirTemp("", "build-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)

	steps := []struct {
		choice RepoChoice
		repo   string
		dirEnv string
		script string
	}{
		{req.Skills, "agentic-skills", "SKILLS_DIR", "install-skills.sh"},
		{req.Plugin, "cluster-update-console-plugin", "CLUSTER_UPDATE_DIR", "install-cluster-update-console.sh"},
		{RepoChoice{Enabled: true, PR: req.CVO.PR}, "cluster-version-operator", "CVO_DIR", "install-cvo.sh"},
	}
	for _, s := range steps {
		if !s.choice.Enabled {
			fmt.Fprintf(log, "\n=> Skipping %s (using the current release's image)\n", s.repo)
			continue
		}
		dir := filepath.Join(work, s.repo)
		if err := clone(ctx, log, s.repo, s.choice.PR, dir); err != nil {
			return err
		}
		fmt.Fprintf(log, "\n=> Running %s...\n", s.script)
		run := scriptTask(s.script, append(env, s.dirEnv+"="+dir))
		if err := run(ctx, log); err != nil {
			return fmt.Errorf("%s failed: %w", s.script, err)
		}
	}
	fmt.Fprintln(log, "\nAll done. Open the CVO check tab to verify.")
	return nil
}

// clone makes a shallow checkout of github.com/openshift/<repo> at its default branch or a PR head.
func clone(ctx context.Context, log io.Writer, repo, pr, dir string) error {
	url := "https://github.com/openshift/" + repo
	what := "default branch"
	if pr != "" {
		what = "PR #" + pr
	}
	fmt.Fprintf(log, "\n=> Cloning %s (%s)...\n", url, what)
	cmds := [][]string{{"git", "clone", "--depth", "1", url, dir}}
	if pr != "" {
		cmds = append(cmds,
			[]string{"git", "-C", dir, "fetch", "--depth", "1", "origin", "pull/" + pr + "/head"},
			[]string{"git", "-C", dir, "checkout", "--quiet", "FETCH_HEAD"})
	}
	cmds = append(cmds, []string{"git", "-C", dir, "log", "-1", "--format=   %h %s"})
	for _, c := range cmds {
		cmd := exec.CommandContext(ctx, c[0], c[1:]...)
		cmd.Stdout, cmd.Stderr = log, log
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%v: %w", c, err)
		}
	}
	return nil
}
