package main

import (
	"testing"

	publicmanifest "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

func TestEmbeddedManifestValidates(t *testing.T) {
	m, err := publicmanifest.Load(manifestJSON)
	if err != nil {
		t.Fatalf("manifest failed SDK validation: %v", err)
	}
	if m.GetPluginId() != "silo-bins" {
		t.Fatalf("plugin_id = %q, want silo-bins", m.GetPluginId())
	}
	if !publicmanifest.SupportsConfigurationCheck(m) {
		t.Fatal("expected metadata.configuration_check = true")
	}
	if len(m.GetHttpRoutes()) < 3 {
		t.Fatalf("expected http_routes entries, got %d", len(m.GetHttpRoutes()))
	}
}
