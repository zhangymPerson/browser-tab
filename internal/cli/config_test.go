package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigShow(t *testing.T) {
	t.Setenv("BTAB_LLM_API_KEY", "sk-test123456")
	out, err := runCmd(t, "config", "show")
	if err != nil {
		t.Fatalf("config show should succeed, got %v", err)
	}
	if !strings.Contains(out, "sk-***") {
		t.Fatalf("config show should redact the api key, got: %q", out)
	}
	if strings.Contains(out, "sk-test123456") {
		t.Fatalf("config show leaked the full api key: %q", out)
	}
	if !strings.Contains(out, "llm_base_url") {
		t.Fatalf("config show should list llm_base_url, got: %q", out)
	}
}

func TestConfigSample(t *testing.T) {
	out, err := runCmd(t, "config", "sample")
	if err != nil {
		t.Fatalf("config sample: %v", err)
	}
	for _, key := range []string{"db", "llm_base_url", "llm_api_key", "llm_model", "llm_timeout"} {
		if !strings.Contains(out, key) {
			t.Errorf("sample missing key %q", key)
		}
	}
	if !strings.Contains(out, "BTAB_LLM_API_KEY") {
		t.Errorf("sample should document the env var for each key")
	}
}

// TestConfigSampleIsValidConfig feeds the sample output back through
// `config show` to prove it parses as a config file (viper/TOML).
func TestConfigSampleIsValidConfig(t *testing.T) {
	out, err := runCmd(t, "config", "sample")
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	o2, err := runCmd(t, "config", "show", "--config", p)
	if err != nil {
		t.Fatalf("sample must parse as a valid config: %v", err)
	}
	if !strings.Contains(o2, "llm_base_url") || !strings.Contains(o2, "llm_timeout") {
		t.Fatalf("show should reflect the parsed sample, got: %q", o2)
	}
}

func TestConfigInit(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	stdout, _, err := runCmdIO(t, "", "config", "init", p)
	if err != nil {
		t.Fatalf("config init: %v", err)
	}
	if !strings.Contains(stdout, "已写入") {
		t.Fatalf("init should report the write, got: %q", stdout)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "llm_base_url") {
		t.Fatalf("written sample missing keys: %q", data)
	}
}

func TestConfigInitRefusesExisting(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := runCmdIO(t, "", "config", "init", p)
	if err == nil {
		t.Fatal("init must refuse an existing file")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Errorf("error should mention --force, got: %q", err.Error())
	}
	data, _ := os.ReadFile(p)
	if string(data) != "keep me" {
		t.Errorf("existing file was modified: %q", data)
	}
}

func TestConfigInitForce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := runCmdIO(t, "", "config", "init", "--force", p); err != nil {
		t.Fatalf("config init --force: %v", err)
	}
	data, _ := os.ReadFile(p)
	if !strings.Contains(string(data), "llm_base_url") {
		t.Fatalf("--force should overwrite with the sample: %q", data)
	}
}

func TestConfigPath(t *testing.T) {
	t.Setenv("BTAB_CONFIG", "")
	out, err := runCmd(t, "config", "path")
	if err != nil {
		t.Fatalf("config path: %v", err)
	}
	if !strings.Contains(out, "btab") || !strings.Contains(out, "config.toml") {
		t.Fatalf("config path should end with btab/config.toml, got: %q", out)
	}
}
