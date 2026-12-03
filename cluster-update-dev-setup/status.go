package main

import (
	"context"
	"net/http"
	"os"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// Status reports which setup steps are already done on the cluster.
type Status struct {
	ClusterVersion string   `json:"clusterVersion"`
	Operator       bool     `json:"operator"`
	LLMProviders   []string `json:"llmProviders"`
	MockGraph      bool     `json:"mockGraph"`
}

func agenticNamespace() string {
	if ns := os.Getenv("AGENTIC_NAMESPACE"); ns != "" {
		return ns
	}
	return "openshift-lightspeed"
}

func (a *App) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, a.status(r.Context()))
}

// status queries the cluster; a failed lookup counts as "not done".
func (a *App) status(ctx context.Context) Status {
	s := Status{LLMProviders: []string{}}

	if cv, err := a.kube.Dyn.Resource(gvrClusterVersion).Get(ctx, "version", metav1.GetOptions{}); err == nil {
		s.ClusterVersion, _, _ = unstructured.NestedString(cv.Object, "status", "desired", "version")
		channel, _, _ := unstructured.NestedString(cv.Object, "spec", "channel")
		s.MockGraph = channel == "mock-upgrade"
	}

	deploy, err := a.kube.Dyn.Resource(gvrDeployment).Namespace(agenticNamespace()).
		Get(ctx, "lightspeed-agentic-operator", metav1.GetOptions{})
	if err == nil {
		ready, _, _ := unstructured.NestedInt64(deploy.Object, "status", "readyReplicas")
		s.Operator = ready > 0
	}

	if list, err := a.kube.Dyn.Resource(gvrLLMProvider).List(ctx, metav1.ListOptions{}); err == nil {
		for _, item := range list.Items {
			s.LLMProviders = append(s.LLMProviders, item.GetName())
		}
	}
	return s
}
