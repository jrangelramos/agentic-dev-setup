package main

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/yaml"
)

const (
	namespace = "cvo-dev"
	appName   = "cluster-update-dev-setup"
)

var (
	gvrDeployment  = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	gvrBuildConfig = schema.GroupVersionResource{Group: "build.openshift.io", Version: "v1", Resource: "buildconfigs"}
	gvrBuild       = schema.GroupVersionResource{Group: "build.openshift.io", Version: "v1", Resource: "builds"}
	gvrRoute       = schema.GroupVersionResource{Group: "route.openshift.io", Version: "v1", Resource: "routes"}
)

// gvrByKind maps the kinds that appear in setup.yaml to their resource.
var gvrByKind = map[string]schema.GroupVersionResource{
	"Namespace":          {Version: "v1", Resource: "namespaces"},
	"ServiceAccount":     {Version: "v1", Resource: "serviceaccounts"},
	"Service":            {Version: "v1", Resource: "services"},
	"ClusterRoleBinding": {Group: "rbac.authorization.k8s.io", Version: "v1", Resource: "clusterrolebindings"},
	"ImageStream":        {Group: "image.openshift.io", Version: "v1", Resource: "imagestreams"},
	"BuildConfig":        gvrBuildConfig,
	"Deployment":         gvrDeployment,
	"Route":              gvrRoute,
}

type cluster struct {
	dyn dynamic.Interface
}

// newCluster builds a dynamic client from a bearer token and API server URL.
// TLS verification is skipped because dev clusters usually have self-signed certs.
func newCluster(server, token string) (*cluster, error) {
	cfg := &rest.Config{
		Host:            server,
		BearerToken:     token,
		TLSClientConfig: rest.TLSClientConfig{Insecure: true},
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &cluster{dyn: dyn}, nil
}

// apply server-side applies every object in manifest (split on ---), in order.
func (c *cluster) apply(ctx context.Context, log io.Writer, manifest []byte) error {
	for _, doc := range strings.Split(string(manifest), "\n---\n") {
		o := &unstructured.Unstructured{}
		if err := yaml.Unmarshal([]byte(doc), &o.Object); err != nil {
			return fmt.Errorf("parse manifest: %w", err)
		}
		if o.GetKind() == "" {
			continue // comment-only or empty document
		}
		gvr, ok := gvrByKind[o.GetKind()]
		if !ok {
			return fmt.Errorf("unsupported kind %q in manifest", o.GetKind())
		}
		res := c.dyn.Resource(gvr)
		var ri dynamic.ResourceInterface = res
		if ns := o.GetNamespace(); ns != "" {
			ri = res.Namespace(ns)
		}
		if _, err := ri.Apply(ctx, o.GetName(), o, metav1.ApplyOptions{FieldManager: appName, Force: true}); err != nil {
			return fmt.Errorf("apply %s/%s: %w", o.GetKind(), o.GetName(), err)
		}
		fmt.Fprintf(log, "  ✓ %s/%s\n", o.GetKind(), o.GetName())
	}
	return nil
}

// waitReady polls the Deployment until it has an available replica, reporting
// the in-cluster build phase as it changes.
func (c *cluster) waitReady(ctx context.Context, log io.Writer, timeout time.Duration) error {
	dep := c.dyn.Resource(gvrDeployment).Namespace(namespace)
	lastPhase := ""
	return wait.PollUntilContextTimeout(ctx, 5*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		if ph := c.buildPhase(ctx); ph != "" && ph != lastPhase {
			fmt.Fprintf(log, "  build: %s\n", ph)
			lastPhase = ph
		}
		d, err := dep.Get(ctx, appName, metav1.GetOptions{})
		if err != nil {
			return false, nil
		}
		gen := d.GetGeneration()
		observed, _, _ := unstructured.NestedInt64(d.Object, "status", "observedGeneration")
		available, _, _ := unstructured.NestedInt64(d.Object, "status", "availableReplicas")
		return observed >= gen && available >= 1, nil
	})
}

// buildPhase returns the phase of the latest build, or "" if none yet.
func (c *cluster) buildPhase(ctx context.Context) string {
	bc, err := c.dyn.Resource(gvrBuildConfig).Namespace(namespace).Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		return ""
	}
	ver, _, _ := unstructured.NestedInt64(bc.Object, "status", "lastVersion")
	if ver == 0 {
		return "starting"
	}
	b, err := c.dyn.Resource(gvrBuild).Namespace(namespace).Get(ctx, fmt.Sprintf("%s-%d", appName, ver), metav1.GetOptions{})
	if err != nil {
		return ""
	}
	ph, _, _ := unstructured.NestedString(b.Object, "status", "phase")
	return ph
}

// routeURL returns the public https URL of the app's route.
func (c *cluster) routeURL(ctx context.Context) (string, error) {
	r, err := c.dyn.Resource(gvrRoute).Namespace(namespace).Get(ctx, appName, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	host, _, _ := unstructured.NestedString(r.Object, "spec", "host")
	if host == "" {
		return "", fmt.Errorf("route %s has no host yet", appName)
	}
	return "https://" + host, nil
}
