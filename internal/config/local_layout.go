package config

import (
	"errors"
	"net/url"

	"go.kenn.io/docbank/document/providerhttp"
)

// LocalLayoutProfile is the built-in profile that reads PDFs and images
// through the configured local layout engine.
const LocalLayoutProfile = "local-layout"

// LocalLayoutEngineDoclingServe is an already-running Docling Serve.
const LocalLayoutEngineDoclingServe = "docling-serve"

// LocalLayoutConfig points docbank at a layout engine already running on
// this host. Docbank never starts or supervises the engine.
type LocalLayoutConfig struct {
	Engine string `toml:"engine"`
	// Endpoint is the engine's loopback origin, such as http://127.0.0.1:5001.
	Endpoint string `toml:"endpoint"`
	// APIKeyEnv names the environment variable holding the engine's API key.
	APIKeyEnv string `toml:"api_key_env"`
}

// Validate checks syntax only; it contacts no server.
func (c LocalLayoutConfig) Validate() error {
	if c.Engine != LocalLayoutEngineDoclingServe {
		return errors.New(`engine must be "docling-serve"`)
	}
	if _, err := providerhttp.NewLoopbackClient(c.Endpoint, 0); err != nil {
		return err
	}
	if parsed, _ := url.Parse(c.Endpoint); (parsed.Path != "" && parsed.Path != "/") || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return errors.New("endpoint must be an origin without a path, query or credentials")
	}
	if c.APIKeyEnv != "" && !environmentVariablePattern.MatchString(c.APIKeyEnv) {
		return errors.New("api_key_env must be an environment variable name")
	}
	return nil
}
