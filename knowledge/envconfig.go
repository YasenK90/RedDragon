package knowledge

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/db"
)

// Environment variables for the embedding provider. NVIDIA_API_KEY is read
// from the environment ONLY — it is never hardcoded, never written to the
// server log, and never serialized back to the UI (the settings row that
// stores it is keyed like every other secret).
const (
	EnvNVIDIAAPIKey      = "NVIDIA_API_KEY"
	EnvEmbeddingProvider = "EMBEDDING_PROVIDER"
	EnvEmbeddingModel    = "EMBEDDING_MODEL"
	EnvEmbeddingDims     = "EMBEDDING_DIMENSIONS"
	EnvEmbeddingBaseURL  = "EMBEDDING_BASE_URL"
)

// Defaults per the NVIDIA integration spec.
const (
	DefaultNVIDIAProvider = "nvidia"
	DefaultNVIDIAModel    = "nvidia/nemotron-3.5-embed-8b"
	DefaultNVIDIADims     = 4096
	DefaultNVIDIABaseURL  = "https://integrate.api.nvidia.com/v1"
)

// SyncEmbedderFromEnv aligns the knowledge_config singleton with the
// embedding-related environment variables. Precedence: when EMBEDDING_PROVIDER
// (or NVIDIA_API_KEY) is set, the environment is authoritative for
// provider/base_url/model/dims and ENABLES semantic retrieval — a UI edit
// persists at runtime but the next restart re-syncs (documented). The API key
// flows only from NVIDIA_API_KEY and is never overwritten by env when the env
// var is absent (a key entered in the UI keeps working).
//
// Stored in the knowledge_config row, which the embedder reads fresh on every
// call — no restart needed beyond this startup sync.
func SyncEmbedderFromEnv(pg *db.DB) error {
	if pg == nil {
		return nil
	}
	provider := strings.ToLower(strings.TrimSpace(os.Getenv(EnvEmbeddingProvider)))
	apiKey := strings.TrimSpace(os.Getenv(EnvNVIDIAAPIKey))
	if provider == "" && apiKey == "" {
		return nil // nothing requested via env: leave the UI configuration alone
	}
	if provider == "" {
		provider = DefaultNVIDIAProvider // a bare NVIDIA_API_KEY implies the NVIDIA provider
	}

	cfg, err := pg.GetKnowledgeConfig()
	if err != nil {
		return fmt.Errorf("read knowledge config: %w", err)
	}
	cfg.Provider = provider
	cfg.Enabled = true

	// Base URL / model / dims: env value if set, else the provider's default.
	if v := strings.TrimSpace(os.Getenv(EnvEmbeddingBaseURL)); v != "" {
		cfg.BaseURL = strings.TrimRight(v, "/")
	} else if provider == ProviderNVIDIA {
		cfg.BaseURL = DefaultNVIDIABaseURL
	}
	if v := strings.TrimSpace(os.Getenv(EnvEmbeddingModel)); v != "" {
		cfg.Model = v
	} else if provider == ProviderNVIDIA {
		cfg.Model = DefaultNVIDIAModel
	}
	if v := strings.TrimSpace(os.Getenv(EnvEmbeddingDims)); v != "" {
		dim, perr := strconv.Atoi(v)
		if perr != nil || dim <= 0 || dim > 65536 {
			return fmt.Errorf("invalid %s %q: want a positive integer", EnvEmbeddingDims, v)
		}
		cfg.Dim = dim
	} else if provider == ProviderNVIDIA {
		cfg.Dim = DefaultNVIDIADims
	}

	// API key: env wins when present; otherwise a UI-stored key survives.
	if apiKey != "" {
		cfg.APIKey = apiKey
	}

	if err := pg.SaveKnowledgeConfigFull(cfg); err != nil {
		return fmt.Errorf("sync knowledge config: %w", err)
	}
	log.Printf("[knowledge] embedder synced from environment: provider=%s model=%s dims=%d base_url=%s key=%s",
		cfg.Provider, cfg.Model, cfg.Dim, cfg.BaseURL, map[bool]string{true: "from " + EnvNVIDIAAPIKey, false: "previously stored"}[apiKey != ""])
	return nil
}
