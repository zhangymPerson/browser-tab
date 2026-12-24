package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

var btabEnvVars = []string{
	"BTAB_DB", "BTAB_CONFIG",
	"BTAB_LLM_BASE_URL", "BTAB_LLM_API_KEY", "BTAB_LLM_MODEL", "BTAB_LLM_TIMEOUT",
}

// clearBTABEnv unsets every BTAB_* variable so tests are hermetic, and
// restores the original environment afterwards.
func clearBTABEnv(t *testing.T) {
	t.Helper()
	saved := map[string]string{}
	for _, k := range btabEnvVars {
		if v, ok := os.LookupEnv(k); ok {
			saved[k] = v
			os.Unsetenv(k)
		}
	}
	t.Cleanup(func() {
		for k, v := range saved {
			os.Setenv(k, v)
		}
	})
	// Point the config file at a path that does not exist: otherwise the
	// developer's real ~/.config/btab/config.toml leaks in and the
	// "defaults" assertions below see their personal endpoint and model.
	t.Setenv("BTAB_CONFIG", filepath.Join(t.TempDir(), "config.toml"))
}

func TestDefaults(t *testing.T) {
	clearBTABEnv(t)
	dp, err := DefaultDBPath()
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLMBaseURL != "https://api.openai.com/v1" {
		t.Errorf("default base url = %q, want %q", cfg.LLMBaseURL, "https://api.openai.com/v1")
	}
	if cfg.LLMModel != "gpt-4o-mini" {
		t.Errorf("default model = %q, want gpt-4o-mini", cfg.LLMModel)
	}
	// 60s, not 30s: slow gateways regularly need more than half a minute and
	// a too-tight default looked like "LLM 不可用" in practice.
	if cfg.LLMTimeout != 60*time.Second {
		t.Errorf("default timeout = %v, want 60s", cfg.LLMTimeout)
	}
	if cfg.DBPath != dp {
		t.Errorf("default db path = %q, want %q", cfg.DBPath, dp)
	}
}

func TestEnvOverride(t *testing.T) {
	clearBTABEnv(t)
	t.Setenv("BTAB_LLM_MODEL", "deepseek-chat")
	cfg, err := Load("", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLMModel != "deepseek-chat" {
		t.Errorf("model = %q, want deepseek-chat (env overrides default)", cfg.LLMModel)
	}
}

func TestEnvDB(t *testing.T) {
	clearBTABEnv(t)
	t.Setenv("BTAB_DB", "/tmp/env-btab.db")
	cfg, err := Load("", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPath != "/tmp/env-btab.db" {
		t.Errorf("db path = %q, want env value /tmp/env-btab.db", cfg.DBPath)
	}
}

func TestFileOverride(t *testing.T) {
	clearBTABEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(cfgPath, []byte("llm_model = \"local-m\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load("", cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.LLMModel != "local-m" {
		t.Errorf("model = %q, want local-m (file overrides default)", cfg.LLMModel)
	}
}

func TestFlagOverEnv(t *testing.T) {
	clearBTABEnv(t)
	t.Setenv("BTAB_DB", "/tmp/y.db")
	cfg, err := Load("/tmp/x.db", "")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DBPath != "/tmp/x.db" {
		t.Errorf("db path = %q, want /tmp/x.db (flag overrides env)", cfg.DBPath)
	}
}

func TestMissingConfigFile(t *testing.T) {
	clearBTABEnv(t)
	cfg, err := Load("", filepath.Join(t.TempDir(), "nope.toml"))
	if err != nil {
		t.Fatalf("missing config file should not error, got %v", err)
	}
	if cfg.DBPath == "" {
		t.Fatal("db path should still resolve when config file is missing")
	}
}
