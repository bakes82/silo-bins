package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

func TestLoadEmbeddedManifestDefaultVersion(t *testing.T) {
	var raw struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(manifestJSON, &raw); err != nil {
		t.Fatalf("unmarshal manifest.json: %v", err)
	}
	if raw.Version == "" {
		t.Fatal("manifest.json version must not be empty")
	}

	m, err := loadEmbeddedManifest("")
	if err != nil {
		t.Fatalf("loadEmbeddedManifest(\"\") error: %v", err)
	}
	if m.GetVersion() != raw.Version {
		t.Fatalf("version = %q, want %q", m.GetVersion(), raw.Version)
	}

	orig := buildVersion
	t.Cleanup(func() { buildVersion = orig })
	buildVersion = ""

	loaded, err := loadManifest()
	if err != nil {
		t.Fatalf("loadManifest() with unset buildVersion error: %v", err)
	}
	if loaded.GetVersion() != raw.Version {
		t.Fatalf("loadManifest() version = %q, want %q", loaded.GetVersion(), raw.Version)
	}
}

func TestLoadEmbeddedManifestVersionOverride(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input string
		want  string
	}{
		{name: "semver override", input: "9.9.9", want: "9.9.9"},
		{name: "trimmed prerelease", input: "  2.4.0-rc.1  ", want: "2.4.0-rc.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m, err := loadEmbeddedManifest(tc.input)
			if err != nil {
				t.Fatalf("loadEmbeddedManifest(%q) error: %v", tc.input, err)
			}
			if m.GetVersion() != tc.want {
				t.Fatalf("version = %q, want %q", m.GetVersion(), tc.want)
			}
		})
	}

	orig := buildVersion
	t.Cleanup(func() { buildVersion = orig })
	buildVersion = "9.9.9"

	loaded, err := loadManifest()
	if err != nil {
		t.Fatalf("loadManifest() with buildVersion=9.9.9 error: %v", err)
	}
	if loaded.GetVersion() != "9.9.9" {
		t.Fatalf("loadManifest() version = %q, want 9.9.9", loaded.GetVersion())
	}
}

func TestCompiledBinaryLdflagsVersionOverride(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		candidate := filepath.Join(runtime.GOROOT(), "bin", "go")
		if _, statErr := os.Stat(candidate); statErr == nil {
			goBin = candidate
		} else {
			t.Skip("go binary not available in PATH or GOROOT")
		}
	}

	binPath := filepath.Join(t.TempDir(), "silo-bins-test")
	buildCmd := exec.Command(goBin, "build", "-trimpath", "-ldflags=-s -w -X main.buildVersion=9.9.9", "-o", binPath, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}

	out, err := exec.Command(binPath, "manifest").Output()
	if err != nil {
		t.Fatalf("running compiled binary manifest subcommand failed: %v", err)
	}

	var reported map[string]any
	if err := json.Unmarshal(out, &reported); err != nil {
		t.Fatalf("unmarshal binary manifest JSON failed: %v\noutput:\n%s", err, string(out))
	}
	if got, _ := reported["version"].(string); got != "9.9.9" {
		t.Fatalf("compiled binary manifest version = %q, want 9.9.9", got)
	}

	binBytes, err := os.ReadFile(binPath)
	if err != nil {
		t.Fatalf("read compiled binary: %v", err)
	}
	sum := sha256.Sum256(binBytes)
	wantChecksum := hex.EncodeToString(sum[:])
	if got, _ := reported["checksum"].(string); got != wantChecksum {
		t.Fatalf("compiled binary manifest checksum = %q, want %q", got, wantChecksum)
	}
}
