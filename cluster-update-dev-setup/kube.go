package main

import (
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
)

var (
	gvrDeployment     = schema.GroupVersionResource{Group: "apps", Version: "v1", Resource: "deployments"}
	gvrClusterVersion = schema.GroupVersionResource{Group: "config.openshift.io", Version: "v1", Resource: "clusterversions"}
	gvrLLMProvider    = schema.GroupVersionResource{Group: "agentic.openshift.io", Version: "v1alpha1", Resource: "llmproviders"}
)

// Kube bundles the REST config and a dynamic client.
type Kube struct {
	Config *rest.Config
	Dyn    dynamic.Interface
}

// newKube uses the in-cluster config, falling back to the local kubeconfig for development.
func newKube() (*Kube, error) {
	cfg, err := rest.InClusterConfig()
	if err != nil {
		rules := clientcmd.NewDefaultClientConfigLoadingRules()
		cfg, err = clientcmd.NewNonInteractiveDeferredLoadingClientConfig(rules, nil).ClientConfig()
		if err != nil {
			return nil, err
		}
	}
	dyn, err := dynamic.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	return &Kube{Config: cfg, Dyn: dyn}, nil
}
