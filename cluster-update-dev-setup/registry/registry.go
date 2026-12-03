// Package registry reads images using the cluster's own credentials: the
// global pull-secret, plus the app's token for the internal registry.
package registry

import (
	"archive/tar"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"slices"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/crane"
	"github.com/google/go-containerregistry/pkg/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/dynamic"
)

// Internal is the in-cluster address of the OpenShift image registry.
const Internal = "image-registry.openshift-image-registry.svc:5000"

// serviceCA signs the internal registry's certificate; mounted in every pod.
const serviceCA = "/var/run/secrets/kubernetes.io/serviceaccount/service-ca.crt"

var gvrSecret = schema.GroupVersionResource{Version: "v1", Resource: "secrets"}

// Keychain authenticates with the cluster pull-secret, and with Token for the internal registry.
type Keychain struct {
	Auths map[string]struct {
		Auth string `json:"auth"`
	} `json:"auths"`
	Token string `json:"-"`
}

// NewKeychain reads openshift-config/pull-secret; token is used for the internal registry.
func NewKeychain(ctx context.Context, dyn dynamic.Interface, token string) (*Keychain, error) {
	s, err := dyn.Resource(gvrSecret).Namespace("openshift-config").Get(ctx, "pull-secret", metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("read cluster pull-secret: %w", err)
	}
	encoded, _, _ := unstructured.NestedString(s.Object, "data", ".dockerconfigjson")
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, err
	}
	kc := &Keychain{Token: token}
	return kc, json.Unmarshal(raw, kc)
}

// Has reports whether the pull-secret has credentials for registry.
func (k *Keychain) Has(registry string) bool {
	_, ok := k.Auths[registry]
	return ok
}

// Resolve implements authn.Keychain.
func (k *Keychain) Resolve(r authn.Resource) (authn.Authenticator, error) {
	if r.RegistryStr() == Internal && k.Token != "" {
		return &authn.Basic{Username: "serviceaccount", Password: k.Token}, nil
	}
	if a, ok := k.Auths[r.RegistryStr()]; ok {
		return authn.FromConfig(authn.AuthConfig{Auth: a.Auth}), nil
	}
	return authn.Anonymous, nil
}

// Options returns crane options using this keychain and a transport that trusts the service CA.
func (k *Keychain) Options(ctx context.Context, platform *v1.Platform) []crane.Option {
	opts := []crane.Option{crane.WithContext(ctx), crane.WithAuthFromKeychain(k), crane.WithTransport(transport())}
	if platform != nil {
		opts = append(opts, crane.WithPlatform(platform))
	}
	return opts
}

func transport() http.RoundTripper {
	t := http.DefaultTransport.(*http.Transport).Clone()
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if pem, err := os.ReadFile(serviceCA); err == nil {
		pool.AppendCertsFromPEM(pem)
	}
	t.TLSClientConfig = &tls.Config{RootCAs: pool}
	return t
}

// ReadFile returns the content of file (e.g. "release-manifests/image-references")
// from image ref, searching layers from the newest down.
func ReadFile(ref, file string, opts []crane.Option) ([]byte, error) {
	img, err := crane.Pull(ref, opts...)
	if err != nil {
		return nil, err
	}
	layers, err := img.Layers()
	if err != nil {
		return nil, err
	}
	for _, layer := range slices.Backward(layers) {
		rc, err := layer.Uncompressed()
		if err != nil {
			return nil, err
		}
		data, err := findInTar(rc, file)
		rc.Close()
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%s not found in %s", file, ref)
}

func findInTar(r io.Reader, file string) ([]byte, error) {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil, os.ErrNotExist
		}
		if err != nil {
			return nil, err
		}
		if path.Clean(h.Name) == file && h.Typeflag == tar.TypeReg {
			return io.ReadAll(tr)
		}
	}
}
