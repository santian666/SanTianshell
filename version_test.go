package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	nodemodecore "santianshell/internal/nodemode/core"
)

func TestSingleVersionSourceOfTruth(t *testing.T) {
	raw, err := os.ReadFile("version.json")
	if err != nil {
		t.Fatalf("read version.json: %v", err)
	}
	var cfg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatalf("unmarshal version.json: %v", err)
	}
	want := strings.TrimPrefix(strings.TrimSpace(cfg.Version), "v")
	if want == "" {
		t.Fatal("version.json version is empty")
	}
	if appVersion != want {
		t.Fatalf("appVersion = %q, want %q", appVersion, want)
	}
	if nodemodecore.FysingboxReleaseAssetTag != "v"+want {
		t.Fatalf("FysingboxReleaseAssetTag = %q, want %q", nodemodecore.FysingboxReleaseAssetTag, "v"+want)
	}
}
