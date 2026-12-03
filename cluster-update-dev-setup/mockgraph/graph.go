package mockgraph

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/google/go-containerregistry/pkg/crane"

	"github.com/jrangelramos/agentic-dev-setup/cluster-update-dev-setup/registry"
)

// MaxTargets is the largest number of upgrade targets the graph may hold.
const MaxTargets = 8

// Pin replaces tag payloads with digest references, which CVO signature verification requires.
func (c *Client) Pin(ctx context.Context, targets []Release) ([]Release, error) {
	kc, err := registry.NewKeychain(ctx, c.Dyn, c.Token)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(targets)
	for i, t := range out {
		if strings.Contains(t.Payload, "@sha256:") {
			continue
		}
		digest, err := crane.Digest(t.Payload, kc.Options(ctx, nil)...)
		if err != nil {
			return nil, fmt.Errorf("resolve digest for %s (check pull credentials): %w", t.Payload, err)
		}
		out[i].Payload = t.Payload[:strings.LastIndex(t.Payload, ":")] + "@" + digest
	}
	return out, nil
}

// Graph builds the Cincinnati graph: the current release with an edge to each target.
func Graph(current Cluster, targets []Release) ([]byte, error) {
	if len(targets) == 0 || len(targets) > MaxTargets {
		return nil, fmt.Errorf("select between 1 and %d targets", MaxTargets)
	}
	g := struct {
		Nodes []Release `json:"nodes"`
		Edges [][2]int  `json:"edges"`
	}{Nodes: append([]Release{{Version: current.Version, Payload: current.Image}}, targets...)}
	for i := range targets {
		g.Edges = append(g.Edges, [2]int{0, i + 1})
	}
	return json.MarshalIndent(g, "", "  ")
}
