package cli

import (
	"bytes"
	"strings"
	"testing"
)

// runCmd executes the root command with args, capturing combined output.
func runCmd(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := NewRootCmd()
	var out, errBuf bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&errBuf)
	root.SetArgs(args)
	err := root.Execute()
	return out.String() + errBuf.String(), err
}

func TestRootHelp(t *testing.T) {
	out, err := runCmd(t)
	if err != nil {
		t.Fatalf("root with no args should print help without error, got %v", err)
	}
	if !strings.Contains(out, "btab") {
		t.Fatalf("help should mention the root command name btab, got: %q", out)
	}
	if !strings.Contains(out, "--db") {
		t.Fatalf("help should list the persistent --db flag, got: %q", out)
	}
}

func TestVersionCmd(t *testing.T) {
	out, err := runCmd(t, "version")
	if err != nil {
		t.Fatalf("version should succeed, got %v", err)
	}
	if !strings.Contains(out, Version) {
		t.Fatalf("version output should contain %q, got: %q", Version, out)
	}
}

func TestUnknownCommand(t *testing.T) {
	_, err := runCmd(t, "nope")
	if err == nil {
		t.Fatal("unknown subcommand should return an error")
	}
}
