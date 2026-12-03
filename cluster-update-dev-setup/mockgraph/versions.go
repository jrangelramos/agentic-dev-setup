// Package mockgraph reimplements deploy-mock-graph.sh: it serves a minimal
// Cincinnati graph from the cluster and points the ClusterVersion at it.
package mockgraph

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	mirrorStable     = "https://mirror.openshift.com/pub/openshift-v4/clients/ocp/"
	mirrorDevPreview = "https://mirror.openshift.com/pub/openshift-v4/clients/ocp-dev-preview/"
	quayRelease      = "quay.io/openshift-release-dev/ocp-release"
	maxUnfiltered    = 20
)

// Release is an OpenShift version and its release payload image.
type Release struct {
	Version string `json:"version"`
	Payload string `json:"payload"`
}

// releaseArch maps a node architecture to the suffix used by release image tags.
var releaseArch = map[string]string{"amd64": "x86_64", "arm64": "aarch64", "ppc64le": "ppc64le", "s390x": "s390x"}

// Versions lists candidate targets from source ("stable", "mirror" or "ci")
// whose version starts with prefix. Without a prefix it returns the newest 20.
func Versions(ctx context.Context, source, prefix, arch string) ([]Release, error) {
	var all []Release
	var err error
	switch source {
	case "ci":
		all, err = ciReleases(ctx, arch)
	case "stable":
		all, err = mirrorReleases(ctx, mirrorStable, arch)
	case "mirror":
		all, err = mirrorReleases(ctx, mirrorDevPreview, arch)
	default:
		return nil, fmt.Errorf("unknown source %q", source)
	}
	if err != nil {
		return nil, err
	}
	return filterSort(all, prefix), nil
}

func ciReleases(ctx context.Context, arch string) ([]Release, error) {
	body, err := get(ctx, fmt.Sprintf("https://%s.ocp.releases.ci.openshift.org/graph", arch))
	if err != nil {
		return nil, err
	}
	var g struct {
		Nodes []Release `json:"nodes"`
	}
	if err := json.Unmarshal(body, &g); err != nil {
		return nil, fmt.Errorf("parse CI graph: %w", err)
	}
	return g.Nodes, nil
}

func mirrorReleases(ctx context.Context, url, arch string) ([]Release, error) {
	body, err := get(ctx, url)
	if err != nil {
		return nil, err
	}
	return parseMirror(body, releaseArch[arch]), nil
}

var mirrorDir = regexp.MustCompile(`href="(\d+\.[^"/]*)/"`)

// parseMirror extracts version directories from a mirror listing page.
func parseMirror(html []byte, tagArch string) []Release {
	var out []Release
	for _, m := range mirrorDir.FindAllSubmatch(html, -1) {
		v := string(m[1])
		out = append(out, Release{Version: v, Payload: fmt.Sprintf("%s:%s-%s", quayRelease, v, tagArch)})
	}
	return out
}

func filterSort(all []Release, prefix string) []Release {
	out := slices.DeleteFunc(slices.Clone(all), func(r Release) bool { return !strings.HasPrefix(r.Version, prefix) })
	slices.SortFunc(out, func(a, b Release) int { return compareVersions(a.Version, b.Version) })
	if prefix == "" && len(out) > maxUnfiltered {
		out = out[len(out)-maxUnfiltered:]
	}
	return out
}

var versionChunk = regexp.MustCompile(`\d+|\D+`)

// compareVersions orders versions naturally (numeric runs compared as numbers), like `sort -V`.
func compareVersions(a, b string) int {
	ca, cb := versionChunk.FindAllString(a, -1), versionChunk.FindAllString(b, -1)
	for i := 0; i < len(ca) && i < len(cb); i++ {
		na, errA := strconv.Atoi(ca[i])
		nb, errB := strconv.Atoi(cb[i])
		var c int
		if errA == nil && errB == nil {
			c = na - nb
		} else {
			c = strings.Compare(ca[i], cb[i])
		}
		if c != 0 {
			return c
		}
	}
	return len(ca) - len(cb)
}

func get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, res.Status)
	}
	return io.ReadAll(res.Body)
}
