package update

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	defaultNPMRegistry = "https://registry.npmjs.org"
	npmPackageName     = "@atlas-coder/atlas-agent"
)

// NPMRegistry returns the configured npm registry URL.
func NPMRegistry() string {
	for _, key := range []string{"NPM_CONFIG_REGISTRY", "npm_config_registry"} {
		if value := strings.TrimSpace(os.Getenv(key)); value != "" {
			return strings.TrimRight(value, "/")
		}
	}
	return defaultNPMRegistry
}

// LatestNPMVersion fetches the version behind the package's latest dist-tag.
// The npm wrapper can lag behind the GitHub release that triggers its
// publication, so callers wait for this version before upgrading.
func LatestNPMVersion(ctx context.Context, registry string) (string, error) {
	if registry == "" {
		registry = NPMRegistry()
	}
	registry = strings.TrimRight(registry, "/")
	endpoint := registry + "/" + npmPackageName + "/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return "", fmt.Errorf("npm registry returned status %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var payload struct {
		Version string `json:"version"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return "", err
	}
	version := strings.TrimPrefix(strings.TrimSpace(payload.Version), "v")
	if version == "" {
		return "", fmt.Errorf("npm registry response for %s/latest has no version", npmPackageName)
	}
	return version, nil
}
