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

func TestManifestRequestsInstallationGrantsWithoutManualKey(t *testing.T) {
	m, err := publicmanifest.Load(manifestJSON)
	if err != nil {
		t.Fatal(err)
	}
	p := m.GetHostApiPermissions()
	if len(p.GetRequired()) != 2 || len(p.GetOptional()) == 0 {
		t.Fatal("manifest must declare required and optional host permissions")
	}
	for _, config := range m.GetGlobalConfigSchema() {
		if config.GetRequired() {
			t.Fatal("automatic access must not require connection configuration")
		}
	}
}
