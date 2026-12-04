package main

import "testing"

func TestParseLogin(t *testing.T) {
	const (
		server = "https://api.cluster.example.com:6443"
		token  = "sha256~abc123"
	)
	cases := []string{
		"oc login --token=sha256~abc123 --server=https://api.cluster.example.com:6443",
		"oc login --server=https://api.cluster.example.com:6443 --token=sha256~abc123",
		"oc login https://api.cluster.example.com:6443 --token=sha256~abc123",
		"  oc login   --token sha256~abc123   --server https://api.cluster.example.com:6443  \n",
	}
	for _, line := range cases {
		gotServer, gotToken, err := parseLogin(line)
		if err != nil {
			t.Fatalf("parseLogin(%q) error: %v", line, err)
		}
		if gotServer != server || gotToken != token {
			t.Errorf("parseLogin(%q) = (%q, %q), want (%q, %q)", line, gotServer, gotToken, server, token)
		}
	}
}

func TestParseLoginMissing(t *testing.T) {
	if _, _, err := parseLogin("oc login --server=https://api:6443"); err == nil {
		t.Error("expected error when token is missing")
	}
}
