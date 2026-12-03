package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/jrangelramos/agentic-dev-setup/cluster-update-dev-setup/mockgraph"
)

func (a *App) graphClient() *mockgraph.Client {
	return &mockgraph.Client{Dyn: a.kube.Dyn, Token: a.kube.Config.BearerToken}
}

func (a *App) handleGraphCurrent(w http.ResponseWriter, r *http.Request) {
	cluster, err := a.graphClient().Cluster(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, cluster)
}

func (a *App) handleGraphVersions(w http.ResponseWriter, r *http.Request) {
	cluster, err := a.graphClient().Cluster(r.Context())
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	q := r.URL.Query()
	releases, err := mockgraph.Versions(r.Context(), q.Get("source"), q.Get("prefix"), cluster.Arch)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, releases)
}

// buildGraph pins the selected targets to digests and returns the graph JSON.
func (a *App) buildGraph(ctx context.Context, targets []mockgraph.Release) ([]byte, error) {
	if len(targets) == 0 || len(targets) > mockgraph.MaxTargets {
		return nil, fmt.Errorf("select between 1 and %d targets", mockgraph.MaxTargets)
	}
	c := a.graphClient()
	cluster, err := c.Cluster(ctx)
	if err != nil {
		return nil, err
	}
	pinned, err := c.Pin(ctx, targets)
	if err != nil {
		return nil, err
	}
	return mockgraph.Graph(cluster, pinned)
}

func readTargets(r *http.Request) ([]mockgraph.Release, error) {
	var targets []mockgraph.Release
	err := json.NewDecoder(r.Body).Decode(&targets)
	return targets, err
}

// handleGraphPreview returns the graph that Deploy would serve, without changing the cluster.
func (a *App) handleGraphPreview(w http.ResponseWriter, r *http.Request) {
	targets, err := readTargets(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	graph, err := a.buildGraph(r.Context(), targets)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(graph)
}

func (a *App) handleGraphDeploy(w http.ResponseWriter, r *http.Request) {
	targets, err := readTargets(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	a.startTask(w, "Deploy mock graph", func(ctx context.Context, log io.Writer) error {
		fmt.Fprintln(log, "=> Resolving target images to digests...")
		graph, err := a.buildGraph(ctx, targets)
		if err != nil {
			return err
		}
		fmt.Fprintf(log, "  ✓ Graph built:\n%s\n", graph)
		return a.graphClient().Deploy(ctx, log, graph)
	})
}

func (a *App) handleGraphDelete(w http.ResponseWriter, r *http.Request) {
	a.startTask(w, "Remove mock graph", a.graphClient().Delete)
}
