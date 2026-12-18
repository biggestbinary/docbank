package main

import (
	"context"
	"fmt"
	"log/slog"

	"go.kenn.io/docbank/document/docling"
	"go.kenn.io/docbank/document/layout"
	"go.kenn.io/docbank/internal/config"
	"go.kenn.io/docbank/internal/processing"
)

const localLayoutSecretBinding = "local-layout"

// localLayoutProfile binds the configured layout engine to the built-in
// local-layout profile. It only connects to an engine that is already
// running; the daemon never starts one.
func localLayoutProfile(ctx context.Context, cfg *config.LocalLayoutConfig, logger *slog.Logger) (processing.ProfileConfig, error) {
	var secrets docling.SecretResolver
	binding := ""
	if cfg.APIKeyEnv != "" {
		binding = localLayoutSecretBinding
		secrets = environmentCredentialSecrets{variables: map[string]string{binding: cfg.APIKeyEnv}}
	}
	engine, err := docling.NewLayoutEngine(docling.LayoutProfile{Endpoint: cfg.Endpoint, SecretBinding: binding}, secrets)
	if err != nil {
		return processing.ProfileConfig{}, err
	}
	if err := engine.Ready(ctx); err != nil {
		// Jobs retry while the engine is down, so an absent engine is not fatal.
		logger.Warn("local layout engine is not ready; jobs wait for it", "endpoint", cfg.Endpoint, "error", err)
	}
	provider, err := layout.New(layout.Profile{Engine: engine})
	if err != nil {
		return processing.ProfileConfig{}, err
	}
	_, profile, err := processing.NewLocalLayoutProfile(provider)
	if err != nil {
		return processing.ProfileConfig{}, fmt.Errorf("building local layout profile: %w", err)
	}
	// A local_process disclosure names no endpoint: the loopback client
	// guarantees the bytes stay on this host.
	profile.RenditionDisclosure = processing.RuntimeDisclosure{ImmediateProcessor: layout.AdapterContract, UltimateProcessor: cfg.Engine}
	return profile, nil
}
