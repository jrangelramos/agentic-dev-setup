// Package cvocheck verifies what the CVO needs to run agentic updates: the
// agentic-skills and cluster-update-console-plugin images in the release
// payload it was started with. It can also restart the CVO, which reads
// those images only at startup.
package cvocheck

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"

	"github.com/jrangelramos/agentic-dev-setup/cluster-update-dev-setup/registry"
)

const (
	cvoNamespace    = "openshift-cluster-version"
	cvoDeployment   = "cluster-version-operator"
	cvoPodSelector  = "k8s-app=cluster-version-operator"
	pluginNamespace = "openshift-cluster-update-console-plugin"
	pluginName      = "cluster-update-console-plugin"
	skillsTag       = "agentic-skills"
	imageRefsFile   = "release-manifests/image-references"
)

var (
	gvrDeployment     = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	gvrPod            = schema.GroupVersionResource{Version: "v1", Resource: "pods"}
	gvrNode           = schema.GroupVersionResource{Version: "v1", Resource: "nodes"}
	gvrCRD            = schema.GroupVersionResource{Group: "apiextensions.k8s.io", Version: "v1", Resource: "customresourcedefinitions"}
	gvrClusterVersion = schema.GroupVersionResource{Group: "config.openshift.io", Version: "v1", Resource: "clusterversions"}
)

// Client talks to the cluster whose CVO is checked.
type Client struct {
	Dyn   dynamic.Interface
	Token string // the app's token, used for the internal registry
}

// Report lists each requirement for the agentic update flow.
type Report struct {
	Version            string `json:"version"`
	ReleaseImage       string `json:"releaseImage"`
	SkillsImage        string `json:"skillsImage"`
	ConsolePluginImage string `json:"consolePluginImage"`
	ImagesError        string `json:"imagesError,omitempty"`
	AgenticRunCRD      bool   `json:"agenticRunCRD"`
	ConsoleCapability  bool   `json:"consoleCapability"`
	PluginDeployed     bool   `json:"pluginDeployed"`
}

// Check inspects the CVO's release payload and the related cluster state.
func (c *Client) Check(ctx context.Context) (Report, error) {
	var r Report
	cv, err := c.Dyn.Resource(gvrClusterVersion).Get(ctx, "version", metav1.GetOptions{})
	if err != nil {
		return r, err
	}
	r.Version, _, _ = unstructured.NestedString(cv.Object, "status", "desired", "version")
	caps, _, _ := unstructured.NestedStringSlice(cv.Object, "status", "capabilities", "enabledCapabilities")
	r.ConsoleCapability = slices.Contains(caps, "Console")

	r.ReleaseImage, err = c.releaseImage(ctx)
	if err != nil {
		return r, err
	}
	if err := c.readImages(ctx, &r); err != nil {
		r.ImagesError = err.Error()
	}

	_, err = c.Dyn.Resource(gvrCRD).Get(ctx, "agenticruns.agentic.openshift.io", metav1.GetOptions{})
	r.AgenticRunCRD = err == nil

	plugin, err := c.Dyn.Resource(gvrDeployment).Namespace(pluginNamespace).Get(ctx, pluginName, metav1.GetOptions{})
	if err == nil {
		ready, _, _ := unstructured.NestedInt64(plugin.Object, "status", "readyReplicas")
		r.PluginDeployed = ready > 0
	}
	return r, nil
}

// releaseImage returns the --release-image argument of the CVO deployment.
func (c *Client) releaseImage(ctx context.Context) (string, error) {
	d, err := c.Dyn.Resource(gvrDeployment).Namespace(cvoNamespace).Get(ctx, cvoDeployment, metav1.GetOptions{})
	if err != nil {
		return "", err
	}
	containers, _, _ := unstructured.NestedSlice(d.Object, "spec", "template", "spec", "containers")
	if len(containers) == 0 {
		return "", fmt.Errorf("CVO deployment has no containers")
	}
	args, _, _ := unstructured.NestedStringSlice(containers[0].(map[string]any), "args")
	for _, a := range args {
		if img, ok := strings.CutPrefix(a, "--release-image="); ok {
			return img, nil
		}
	}
	return "", fmt.Errorf("--release-image not found in CVO deployment args")
}

// readImages fills the skills and console plugin images from the payload's image-references.
func (c *Client) readImages(ctx context.Context, r *Report) error {
	kc, err := registry.NewKeychain(ctx, c.Dyn, c.Token)
	if err != nil {
		return err
	}
	platform, err := c.platform(ctx)
	if err != nil {
		return err
	}
	raw, err := registry.ReadFile(r.ReleaseImage, imageRefsFile, kc.Options(ctx, platform))
	if err != nil {
		return err
	}
	r.SkillsImage, r.ConsolePluginImage, err = parseImageReferences(raw)
	return err
}

// parseImageReferences returns the skills and console plugin images, as the CVO reads them.
func parseImageReferences(raw []byte) (skills, plugin string, err error) {
	var refs struct {
		Spec struct {
			Tags []struct {
				Name string `json:"name"`
				From *struct {
					Kind string `json:"kind"`
					Name string `json:"name"`
				} `json:"from"`
			} `json:"tags"`
		} `json:"spec"`
	}
	if err := json.Unmarshal(raw, &refs); err != nil {
		return "", "", fmt.Errorf("parse image-references: %w", err)
	}
	for _, t := range refs.Spec.Tags {
		if t.From == nil || t.From.Kind != "DockerImage" {
			continue
		}
		switch t.Name {
		case skillsTag:
			skills = t.From.Name
		case pluginName:
			plugin = t.From.Name
		}
	}
	return skills, plugin, nil
}

func (c *Client) platform(ctx context.Context) (*v1.Platform, error) {
	nodes, err := c.Dyn.Resource(gvrNode).List(ctx, metav1.ListOptions{Limit: 1})
	if err != nil || len(nodes.Items) == 0 {
		return nil, fmt.Errorf("read node architecture: %v", err)
	}
	return &v1.Platform{OS: "linux", Architecture: nodes.Items[0].GetLabels()["kubernetes.io/arch"]}, nil
}

// Restart scales the CVO to zero and back to one so it re-reads its release payload.
func (c *Client) Restart(ctx context.Context, log io.Writer) error {
	fmt.Fprintln(log, "=> Scaling the CVO down to 0...")
	if err := c.scale(ctx, 0); err != nil {
		return err
	}
	if err := c.waitPods(ctx, 0, 2*time.Minute); err != nil {
		return fmt.Errorf("CVO pod did not stop: %w", err)
	}
	fmt.Fprintln(log, "  ✓ CVO pod stopped")

	fmt.Fprintln(log, "=> Scaling the CVO up to 1...")
	if err := c.scale(ctx, 1); err != nil {
		return err
	}
	if err := c.waitPods(ctx, 1, 5*time.Minute); err != nil {
		return fmt.Errorf("CVO pod did not become ready: %w", err)
	}
	fmt.Fprintln(log, "  ✓ CVO pod is running and ready\n\nCVO restarted.")
	return nil
}

func (c *Client) scale(ctx context.Context, replicas int) error {
	patch := fmt.Appendf(nil, `{"spec":{"replicas":%d}}`, replicas)
	_, err := c.Dyn.Resource(gvrDeployment).Namespace(cvoNamespace).
		Patch(ctx, cvoDeployment, types.MergePatchType, patch, metav1.PatchOptions{})
	if err != nil {
		return fmt.Errorf("scale CVO to %d: %w", replicas, err)
	}
	return nil
}

// waitPods waits until exactly want CVO pods exist and all of them are ready.
func (c *Client) waitPods(ctx context.Context, want int, timeout time.Duration) error {
	pods := c.Dyn.Resource(gvrPod).Namespace(cvoNamespace)
	return wait.PollUntilContextTimeout(ctx, 3*time.Second, timeout, true, func(ctx context.Context) (bool, error) {
		list, err := pods.List(ctx, metav1.ListOptions{LabelSelector: cvoPodSelector})
		if apierrors.IsNotFound(err) {
			return want == 0, nil
		}
		if err != nil || len(list.Items) != want {
			return false, nil
		}
		for _, p := range list.Items {
			if !podReady(p) {
				return false, nil
			}
		}
		return true, nil
	})
}

func podReady(p unstructured.Unstructured) bool {
	conds, _, _ := unstructured.NestedSlice(p.Object, "status", "conditions")
	for _, c := range conds {
		m := c.(map[string]any)
		if m["type"] == "Ready" {
			return m["status"] == "True"
		}
	}
	return false
}
