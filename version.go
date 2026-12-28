package main

import (
	_ "embed"
	"encoding/json"
	"strings"

	nodemodecore "santianshell/internal/nodemode/core"
)

//go:embed version.json
var embeddedVersionJSON []byte

var appVersion = loadEmbeddedAppVersion()

func loadEmbeddedAppVersion() string {
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(embeddedVersionJSON, &meta); err != nil {
		panic("invalid embedded version.json: " + err.Error())
	}
	v := strings.TrimPrefix(strings.TrimSpace(meta.Version), "v")
	if v == "" {
		panic("embedded version.json has empty version")
	}
	nodemodecore.SetReleaseAssetTag("v" + v)
	return v
}
