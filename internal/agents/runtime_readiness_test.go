package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMetadataCannotOverrideRuntimeAuthorization(t *testing.T) {
	root := t.TempDir()
	gatePath := filepath.Join(root, "runtime-gate.json")
	original := time.Now().UTC().Add(-48 * time.Hour).Truncate(time.Second)
	gate := map[string]any{"enabled": true, "model": "deepseek/deepseek-v4.1-flash-1017", "image": "nousresearch/hermes-agent@sha256:abc", "validated_at": original}
	metadata := map[string]any{"model": gate["model"], "image": gate["image"], "validated_at": time.Now().UTC()}
	write := func(path string, value any) {
		t.Helper()
		b, _ := json.Marshal(value)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(gatePath, gate)
	write(filepath.Join(root, "runtime-metadata.json"), metadata)
	_, inference, err := runtimeReadiness(gatePath)
	if err != nil || !inference.Equal(original) {
		t.Fatalf("fresh metadata lost original inference proof: %v %v", inference, err)
	}
	gate["enabled"] = false
	write(gatePath, gate)
	if _, _, err = runtimeReadiness(gatePath); err == nil {
		t.Fatal("fresh metadata restored revoked authorization")
	}
	gate["enabled"] = true
	write(gatePath, gate)
	metadata["image"] = "other@sha256:abc"
	write(filepath.Join(root, "runtime-metadata.json"), metadata)
	if _, _, err = runtimeReadiness(gatePath); err == nil {
		t.Fatal("metadata for another image was accepted")
	}
	metadata["image"] = gate["image"]
	metadata["error"] = "ValueError"
	write(filepath.Join(root, "runtime-metadata.json"), metadata)
	if _, _, err = runtimeReadiness(gatePath); err == nil {
		t.Fatal("failed metadata validation was accepted")
	}
}
