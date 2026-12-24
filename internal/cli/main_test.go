package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain makes the whole package hermetic. Without it, config.Load in
// the commands under test picks up the developer's real
// ~/.config/btab/config.toml; an API key sitting there made "offline"
// tests call the network and quietly perturb tag/count assertions.
// Per-test overrides via t.Setenv (e.g. BTAB_LLM_BASE_URL) still win.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "btab-test-config")
	if err != nil {
		panic(err)
	}
	os.Setenv("BTAB_CONFIG", filepath.Join(dir, "config.toml"))
	os.Setenv("BTAB_DB", filepath.Join(dir, "btab.db"))

	code := m.Run()

	os.RemoveAll(dir)
	os.Exit(code)
}
