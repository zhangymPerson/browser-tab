package cli

import (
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
