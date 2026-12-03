package mockgraph

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestParseMirror(t *testing.T) {
	html := []byte(`<a href="../">../</a><a href="4.17.10/">4.17.10/</a>
<a href="latest-4.17/">latest</a><a href="4.17.9/">4.17.9/</a><a href="stable/">stable</a>`)
	got := parseMirror(html, "x86_64")
	want := []Release{
		{"4.17.10", "quay.io/openshift-release-dev/ocp-release:4.17.10-x86_64"},
		{"4.17.9", "quay.io/openshift-release-dev/ocp-release:4.17.9-x86_64"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFilterSortIsNatural(t *testing.T) {
	in := []Release{{Version: "5.1.10"}, {Version: "5.1.9"}, {Version: "5.0.3"}, {Version: "5.1.0-ec.2"}, {Version: "5.1.0-ec.10"}}
	var got []string
	for _, r := range filterSort(in, "5.1") {
		got = append(got, r.Version)
	}
	want := []string{"5.1.0-ec.2", "5.1.0-ec.10", "5.1.9", "5.1.10"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestGraphMatchesScriptShape(t *testing.T) {
	cur := Cluster{Version: "5.1.0", Image: "img@sha256:a"}
	raw, err := Graph(cur, []Release{{"5.1.1", "p1"}, {"5.1.2", "p2"}})
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Nodes []Release
		Edges [][2]int
	}
	json.Unmarshal(raw, &g)
	if len(g.Nodes) != 3 || g.Nodes[0].Payload != "img@sha256:a" {
		t.Fatalf("nodes = %v", g.Nodes)
	}
	if !slices.Equal(g.Edges, [][2]int{{0, 1}, {0, 2}}) {
		t.Fatalf("edges = %v", g.Edges)
	}
	if _, err := Graph(cur, nil); err == nil {
		t.Fatal("want error for zero targets")
	}
}

func TestManifestsInjectGraph(t *testing.T) {
	objs, err := manifests([]byte(`{"nodes":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, o := range objs {
		kinds = append(kinds, o.GetKind())
		if o.GetKind() == "ConfigMap" && o.Object["data"].(map[string]any)["graph.json"] != `{"nodes":[]}` {
			t.Fatal("graph.json not injected")
		}
	}
	if want := []string{"Namespace", "ConfigMap", "Deployment", "Service", "Route"}; !slices.Equal(kinds, want) {
		t.Fatalf("kinds = %v", kinds)
	}
}
