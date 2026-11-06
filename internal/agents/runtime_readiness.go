package agents

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Metadata refresh never writes this operator-owned authorization file.
func runtimeReadiness(gatePath string) (time.Time, time.Time, error) {
	var gate struct {
		Enabled              bool      `json:"enabled"`
		ValidatedAt          time.Time `json:"validated_at"`
		InferenceValidatedAt time.Time `json:"inference_validated_at"`
		Model                string    `json:"model"`
		Image                string    `json:"image"`
		MetadataError        string    `json:"metadata_error"`
	}
	data, err := os.ReadFile(gatePath)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	if err = json.Unmarshal(data, &gate); err != nil {
		return time.Time{}, time.Time{}, err
	}
	if !gate.Enabled || gate.MetadataError != "" || gate.Model != "deepseek/deepseek-v4.1-flash-1017" || !strings.Contains(gate.Image, "@sha256:") || gate.ValidatedAt.IsZero() || gate.ValidatedAt.After(time.Now().Add(time.Minute)) {
		return time.Time{}, time.Time{}, fmt.Errorf("operator runtime authorization missing or revoked")
	}
	at := gate.ValidatedAt
	data, err = os.ReadFile(filepath.Join(filepath.Dir(gatePath), "runtime-metadata.json"))
	if err == nil {
		var metadata struct {
			Model       string    `json:"model"`
			Image       string    `json:"image"`
			ValidatedAt time.Time `json:"validated_at"`
			Error       string    `json:"error"`
		}
		if err = json.Unmarshal(data, &metadata); err != nil {
			return time.Time{}, time.Time{}, err
		}
		if metadata.Error != "" || metadata.Model != gate.Model || metadata.Image != gate.Image {
			return time.Time{}, time.Time{}, fmt.Errorf("runtime metadata failed or does not match authorized model/image")
		}
		at = metadata.ValidatedAt
	} else if !os.IsNotExist(err) {
		return time.Time{}, time.Time{}, err
	}
	if at.IsZero() || time.Since(at) > 24*time.Hour || at.After(time.Now().Add(time.Minute)) {
		return time.Time{}, time.Time{}, fmt.Errorf("runtime validation expired or invalid")
	}
	inference := gate.InferenceValidatedAt
	if inference.IsZero() {
		inference = gate.ValidatedAt
	}
	return at, inference, nil
}
