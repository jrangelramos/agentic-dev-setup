package mockgraph

import (
	"context"
	"fmt"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"

	"github.com/jrangelramos/agentic-dev-setup/cluster-update-dev-setup/registry"
)

const ciRegistry = "registry.ci.openshift.org"

var (
	gvrClusterVersion = schema.GroupVersionResource{Group: "config.openshift.io", Version: "v1", Resource: "clusterversions"}
	gvrNode           = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
)

// Client talks to the cluster the mock graph is deployed on.
type Client struct {
	Dyn   dynamic.Interface
	Token string // the app's token, used for the internal registry
}

// Cluster describes the current release and what the mock graph needs to know.
type Cluster struct {
	Version string `json:"version"`
	Image   string `json:"image"`
	Arch    string `json:"arch"`
	CIAuth  bool   `json:"ciAuth"`
}

// Cluster reads the current release, node architecture and CI pull-secret presence.
func (c *Client) Cluster(ctx context.Context) (Cluster, error) {
	cv, err := c.Dyn.Resource(gvrClusterVersion).Get(ctx, "version", metav1.GetOptions{})
	if err != nil {
		return Cluster{}, err
	}
	var out Cluster
	out.Version, _, _ = unstructured.NestedString(cv.Object, "status", "desired", "version")
	out.Image, _, _ = unstructured.NestedString(cv.Object, "status", "desired", "image")
	if out.Version == "" || out.Image == "" {
		return Cluster{}, fmt.Errorf("could not determine cluster version or release image")
	}

	nodes, err := c.Dyn.Resource(gvrNode).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil || len(nodes.Items) == 0 {
		return Cluster{}, fmt.Errorf("read node architecture: %v", err)
	}
	out.Arch = nodes.Items[0].GetLabels()["kubernetes.io/arch"]

	kc, err := registry.NewKeychain(ctx, c.Dyn, c.Token)
	if err != nil {
		return Cluster{}, err
	}
	out.CIAuth = kc.Has(ciRegistry)
	return out, nil
}
