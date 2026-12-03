package mockgraph

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"sigs.k8s.io/yaml"
)

// Namespace is where the mock graph server runs.
const Namespace = "mock-graph"

const (
	fieldManager = "cluster-update-dev-setup"
	mockChannel  = "mock-upgrade"
)

//go:embed manifests.yaml
var manifestsYAML string

var gvrByKind = map[string]schema.GroupVersionResource{
	"Namespace":  {Version: "v1", Resource: "namespaces"},
	"ConfigMap":  {Version: "v1", Resource: "configmaps"},
	"Service":    {Version: "v1", Resource: "services"},
	"Deployment": {Group: "apps", Version: "v1", Resource: "deployments"},
	"Route":      {Group: "route.openshift.io", Version: "v1", Resource: "routes"},
}

// Deploy serves graphJSON from nginx in the cluster and points the ClusterVersion at it.
func (c *Client) Deploy(ctx context.Context, log io.Writer, graphJSON []byte) error {
	objs, err := manifests(graphJSON)
	if err != nil {
		return err
	}
	fmt.Fprintf(log, "=> Applying objects in namespace %s...\n", Namespace)
	for _, o := range objs {
		_, err := c.resource(o).Apply(ctx, o.GetName(), o, metav1.ApplyOptions{FieldManager: fieldManager, Force: true})
		if err != nil {
			return fmt.Errorf("apply %s/%s: %w", o.GetKind(), o.GetName(), err)
		}
		fmt.Fprintf(log, "  ✓ %s/%s\n", o.GetKind(), o.GetName())
	}

	fmt.Fprintln(log, "=> Waiting for deployment/mock-graph (timeout 120s)...")
	if err := c.waitDeployment(ctx, 120*time.Second); err != nil {
		return fmt.Errorf("deployment/mock-graph did not become ready: %w", err)
	}
	fmt.Fprintln(log, "  ✓ deployment/mock-graph is ready")

	host, err := c.routeHost(ctx)
	if err != nil {
		return err
	}
	upstream := "http://" + host
	fmt.Fprintln(log, "=> Waiting for route to become responsive...")
	if waitHTTP(ctx, upstream, 60*time.Second) {
		fmt.Fprintf(log, "  ✓ Route is live: %s\n", upstream)
	} else {
		fmt.Fprintf(log, "  ⚠ Route did not answer from inside the cluster yet: %s (continuing)\n", upstream)
	}

	fmt.Fprintln(log, "=> Patching clusterversion upstream...")
	time.Sleep(5 * time.Second) // CVO needs a moment to settle before accepting the new graph.
	if err := c.patchUpstream(ctx, upstream, mockChannel); err != nil {
		return err
	}
	fmt.Fprintf(log, "  ✓ Set upstream → %s\n  ✓ Set channel  → %s\n", upstream, mockChannel)
	fmt.Fprintln(log, "\nMock Cincinnati graph deployed! Check Administration → Cluster Settings for the available updates.")
	return nil
}

// Delete restores the ClusterVersion upstream and removes the mock graph namespace.
func (c *Client) Delete(ctx context.Context, log io.Writer) error {
	fmt.Fprintln(log, "=> Clearing clusterversion upstream...")
	if err := c.patchUpstream(ctx, "", ""); err != nil {
		return err
	}
	fmt.Fprintln(log, "  ✓ Cleared spec.upstream and spec.channel")

	fmt.Fprintf(log, "=> Deleting namespace %s...\n", Namespace)
	err := c.Dyn.Resource(gvrByKind["Namespace"]).Delete(ctx, Namespace, metav1.DeleteOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	fmt.Fprintln(log, "  ✓ Namespace deleted\n\nMock graph removed.")
	return nil
}

// manifests parses the embedded objects and injects the graph and its hash.
func manifests(graphJSON []byte) ([]*unstructured.Unstructured, error) {
	sum := sha256.Sum256(graphJSON)
	var objs []*unstructured.Unstructured
	for _, doc := range strings.Split(manifestsYAML, "\n---\n") {
		o := &unstructured.Unstructured{}
		if err := yaml.Unmarshal([]byte(doc), &o.Object); err != nil {
			return nil, err
		}
		switch o.GetKind() {
		case "ConfigMap":
			unstructured.SetNestedField(o.Object, string(graphJSON), "data", "graph.json")
		case "Deployment":
			unstructured.SetNestedField(o.Object, hex.EncodeToString(sum[:])[:8],
				"spec", "template", "metadata", "annotations", "mock-graph/config-hash")
		}
		objs = append(objs, o)
	}
	return objs, nil
}

func (c *Client) resource(o *unstructured.Unstructured) dynamic.ResourceInterface {
	res := c.Dyn.Resource(gvrByKind[o.GetKind()])
	if ns := o.GetNamespace(); ns != "" {
		return res.Namespace(ns)
	}
	return res
}

func (c *Client) waitDeployment(ctx context.Context, timeout time.Duration) error {
	res := c.Dyn.Resource(gvrByKind["Deployment"]).Namespace(Namespace)
	return wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		d, err := res.Get(ctx, "mock-graph", metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		gen := d.GetGeneration()
		observed, _, _ := unstructured.NestedInt64(d.Object, "status", "observedGeneration")
		updated, _, _ := unstructured.NestedInt64(d.Object, "status", "updatedReplicas")
		available, _, _ := unstructured.NestedInt64(d.Object, "status", "availableReplicas")
		total, _, _ := unstructured.NestedInt64(d.Object, "status", "replicas")
		return observed >= gen && updated >= 1 && available >= 1 && total == updated, nil
	})
}

func (c *Client) routeHost(ctx context.Context) (string, error) {
	r, err := c.Dyn.Resource(gvrByKind["Route"]).Namespace(Namespace).Get(ctx, "mock-graph", metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	host, _, _ := unstructured.NestedString(r.Object, "spec", "host")
	if host == "" {
		return "", fmt.Errorf("route mock-graph has no host")
	}
	return host, nil
}

// waitHTTP polls url until it answers or timeout passes.
func waitHTTP(ctx context.Context, url string, timeout time.Duration) bool {
	client := http.Client{Timeout: 3 * time.Second}
	err := wait.PollUntilContextTimeout(ctx, 2*time.Second, timeout, true, func(context.Context) (bool, error) {
		res, err := client.Get(url)
		if err != nil {
			return false, nil
		}
		res.Body.Close()
		return true, nil
	})
	return err == nil
}

func (c *Client) patchUpstream(ctx context.Context, upstream, channel string) error {
	patch, _ := json.Marshal(map[string]any{"spec": map[string]string{"upstream": upstream, "channel": channel}})
	_, err := c.Dyn.Resource(gvrClusterVersion).Patch(ctx, "version", types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("patch clusterversion: %w", err)
	}
	return nil
}
