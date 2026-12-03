package cvocheck

import "testing"

func TestParseImageReferences(t *testing.T) {
	raw := []byte(`{"kind":"ImageStream","spec":{"tags":[
		{"name":"cli","from":{"kind":"DockerImage","name":"quay.io/cli@sha256:1"}},
		{"name":"agentic-skills","from":{"kind":"DockerImage","name":"quay.io/skills@sha256:2"}},
		{"name":"cluster-update-console-plugin","from":{"kind":"ImageStreamTag","name":"ignored"}}
	]}}`)
	skills, plugin, err := parseImageReferences(raw)
	if err != nil {
		t.Fatal(err)
	}
	if skills != "quay.io/skills@sha256:2" {
		t.Errorf("skills = %q", skills)
	}
	if plugin != "" {
		t.Errorf("plugin = %q, want empty (non-DockerImage tags are ignored, like the CVO)", plugin)
	}
}
