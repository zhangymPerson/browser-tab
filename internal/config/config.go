package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/spf13/viper"
)

// Config is the resolved runtime configuration. Precedence (highest first):
// command flag > environment variable > config file > default.
type Config struct {
	DBPath     string // resolved SQLite database path
	ConfigFile string // resolved config file path (may not exist)
	LLMBaseURL string
	LLMAPIKey  string
	LLMModel   string
	LLMTimeout time.Duration
	// NoLLM is set by the add/extract --no-llm flag. The LLM layer lands in
	// a later milestone; this field is reserved so the flag has a home now.
	NoLLM bool
}

// DefaultDBPath returns the platform default database path:
// Unix: $XDG_DATA_HOME/btab/btab.db or ~/.local/share/btab/btab.db
// Windows: %APPDATA%\btab\btab.db
func DefaultDBPath() (string, error) {
	if runtime.GOOS == "windows" {
		base, err := os.UserConfigDir() // %AppData%
		if err != nil {
			return "", err
		}
		return filepath.Join(base, "btab", "btab.db"), nil
	}
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "btab", "btab.db"), nil
}

// DefaultConfigPath returns the platform default config file path:
// Unix: $XDG_CONFIG_HOME/btab/config.toml or ~/.config/btab/config.toml
// Windows: %APPDATA%\btab\config.toml
func DefaultConfigPath() (string, error) {
	if runtime.GOOS == "windows" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(base, "btab", "config.toml"), nil
	}
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "btab", "config.toml"), nil
}

// Load resolves the effective configuration. dbFlag and configFlag come
// from the --db / --config command flags ("" = not given). A missing
// config file is not an error; defaults apply.
func Load(dbFlag, configFlag string) (*Config, error) {
	v := viper.New()
	v.SetDefault("llm_base_url", "https://api.openai.com/v1")
	v.SetDefault("llm_api_key", "")
	v.SetDefault("llm_model", "gpt-4o-mini")
	v.SetDefault("llm_timeout", "60s")

	cfgPath := configFlag
	if cfgPath == "" {
		cfgPath = os.Getenv("BTAB_CONFIG")
	}
	if cfgPath == "" {
		p, err := DefaultConfigPath()
		if err != nil {
			return nil, err
		}
		cfgPath = p
	}
	v.SetConfigFile(cfgPath)
	if err := v.ReadInConfig(); err != nil {
		// Missing config file is not an error: defaults apply.
		// With an explicit SetConfigFile viper surfaces a *fs.PathError,
		// so match on fs.ErrNotExist rather than viper's not-found type.
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}

	v.SetEnvPrefix("BTAB")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	// DB path: flag > env > config file > default.
	dbPath := dbFlag
	if dbPath == "" {
		dbPath = v.GetString("db") // BTAB_DB env or db key in config file
	}
	if dbPath == "" {
		p, err := DefaultDBPath()
		if err != nil {
			return nil, err
		}
		dbPath = p
	}

	timeout, err := time.ParseDuration(v.GetString("llm_timeout"))
	if err != nil || timeout <= 0 {
		timeout = 30 * time.Second
	}

	return &Config{
		DBPath:     dbPath,
		ConfigFile: cfgPath,
		LLMBaseURL: v.GetString("llm_base_url"),
		LLMAPIKey:  v.GetString("llm_api_key"),
		LLMModel:   v.GetString("llm_model"),
		LLMTimeout: timeout,
	}, nil
}
