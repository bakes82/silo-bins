package main

import (
	"context"
	_ "embed"
	"log"
	"os"
	"strings"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	publicmanifest "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
	sdkruntime "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/runtime"

	"github.com/bakes82/silo-bins/internal/server"
	"github.com/bakes82/silo-bins/internal/service"
)

//go:embed manifest.json
var manifestJSON []byte

// buildVersion may be injected at link time via:
//
//	-ldflags "-X main.buildVersion=<version>"
//
// When unset or blank, the version declared in manifest.json is used.
var buildVersion string

func loadEmbeddedManifest(versionOverride string) (*pluginv1.PluginManifest, error) {
	m, err := publicmanifest.Load(manifestJSON)
	if err != nil {
		return nil, err
	}
	if v := strings.TrimSpace(versionOverride); v != "" {
		m.Version = v
		if err := publicmanifest.Validate(m); err != nil {
			return nil, err
		}
	}
	return m, nil
}

func loadManifest() (*pluginv1.PluginManifest, error) {
	return loadEmbeddedManifest(buildVersion)
}

func main() {
	m, err := loadManifest()
	if err != nil {
		log.Fatalf("silo-bins: invalid embedded manifest: %v", err)
	}

	if len(os.Args) > 1 && os.Args[1] == "manifest" {
		stub := server.New(nil)
		sdkruntime.ServeManifestWithOptions(
			manifestJSON,
			m.GetVersion(),
			sdkruntime.CapabilityServers{
				HttpRoutes:    stub,
				ScheduledTask: stub,
			},
			sdkruntime.WithConfigurationChecks(stub),
		)
		return
	}

	svc, err := service.NewStartup("/var/lib/silo/silo-bins")
	if err != nil {
		log.Fatalf("silo-bins: failed to initialize persistent store: %v", err)
	}
	defer func() {
		_ = svc.Close()
	}()

	srv := server.New(svc)

	watchdogCtx, cancelWatchdog := context.WithCancel(context.Background())
	defer cancelWatchdog()
	svc.StartWatchdog(watchdogCtx, 30*time.Second)

	sdkruntime.ServeManifestWithOptions(
		manifestJSON,
		m.GetVersion(),
		sdkruntime.CapabilityServers{
			HttpRoutes:    srv,
			ScheduledTask: srv,
		},
		sdkruntime.WithConfigure(func(_ context.Context, entries []*pluginv1.ConfigEntry) error {
			cfg := server.ParseConfig(entries)
			return svc.Configure(cfg)
		}),
		sdkruntime.WithConfigurationChecks(srv),
	)
}
