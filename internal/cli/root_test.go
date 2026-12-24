package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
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
	if !strings.Contains(out, "btab "+Version) {
		t.Fatalf("version output should contain %q, got: %q", "btab "+Version, out)
	}
}

// withBuildInfo temporarily sets the build-time variables (normally
// injected via -ldflags) and restores them afterwards.
func withBuildInfo(t *testing.T, v, commit, buildTime string) {
	t.Helper()
	savedV, savedC, savedT := Version, BuildCommit, BuildTime
	t.Cleanup(func() {
		Version, BuildCommit, BuildTime = savedV, savedC, savedT
	})
	Version, BuildCommit, BuildTime = v, commit, buildTime
}

func TestVersionBuildInfo(t *testing.T) {
	withBuildInfo(t, "v0.2.0", "abc1234", "2026-12-23T19:50:17Z")
	out, err := runCmd(t, "version")
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	for _, want := range []string{"btab v0.2.0", "abc1234", "2026-12-23T19:50:17Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("version should contain %q, got: %q", want, out)
		}
	}
}

func TestVersionFlag(t *testing.T) {
	withBuildInfo(t, "v0.2.0", "abc1234", "2026-12-23T19:50:17Z")
	out, err := runCmd(t, "--version")
	if err != nil {
		t.Fatalf("--version: %v", err)
	}
	if !strings.Contains(out, "btab v0.2.0") || !strings.Contains(out, "abc1234") {
		t.Fatalf("--version should carry build info, got: %q", out)
	}
}

func TestUnknownCommand(t *testing.T) {
	_, err := runCmd(t, "nope")
	if err == nil {
		t.Fatal("unknown subcommand should return an error")
	}
}

func TestCompletionBash(t *testing.T) {
	clearBTABEnv(t)
	out, err := runCmd(t, "completion", "bash")
	if err != nil {
		t.Fatalf("completion bash: %v", err)
	}
	if !strings.Contains(out, "btab") {
		t.Fatalf("bash completion should reference btab, got: %q", out[:min(len(out), 80)])
	}
}

func TestCompletionFish(t *testing.T) {
	clearBTABEnv(t)
	out, err := runCmd(t, "completion", "fish")
	if err != nil {
		t.Fatalf("completion fish: %v", err)
	}
	if !strings.Contains(out, "complete") {
		t.Fatalf("fish completion should contain complete directives, got: %q", out[:min(len(out), 80)])
	}
}

func TestCompletionUnknownShell(t *testing.T) {
	clearBTABEnv(t)
	_, err := runCmd(t, "completion", "tcsh")
	if err == nil {
		t.Fatal("unsupported shell should error")
	}
}

// `btab completion` without a shell must teach you how to install it
// instead of leaking cobra's "accepts 1 arg(s), received 0".
func TestCompletionWithoutArgsPrintsSetup(t *testing.T) {
	clearBTABEnv(t)
	out, err := runCmd(t, "completion")
	if err != nil {
		t.Fatalf("completion without args should not fail: %v", err)
	}
	if strings.Contains(out, "accepts 1 arg") {
		t.Errorf("output leaks cobra's arg error:\n%s", out)
	}
	for _, want := range []string{
		"bash", "zsh", "fish", "powershell",
		`eval "$(btab completion bash)"`, // macOS 自带的 bash 3.2 不支持 source <(...)
		"source <(btab completion zsh)",
		"btab completion fish | source",
		"~/.config/fish/completions/btab.fish",
		"$PROFILE",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("completion setup missing %q:\n%s", want, out)
		}
	}
}

// An unknown shell keeps failing, but points at the setup text.
func TestCompletionUnknownShellMentionsSetup(t *testing.T) {
	clearBTABEnv(t)
	out, err := runCmd(t, "completion", "tcsh")
	if err == nil {
		t.Fatal("completion tcsh should fail")
	}
	if !strings.Contains(err.Error(), "btab completion") {
		t.Errorf("error should point at `btab completion`: %v", err)
	}
	if strings.Contains(out, "accepts 1 arg") {
		t.Errorf("output leaks cobra's arg error:\n%s", out)
	}
}

// zsh only defines compdef after compinit; the generated script must fix
// that itself so `source <(btab completion zsh)` works in a bare zsh
// (regression: "command not found: compdef").
func TestCompletionZshDefinesCompdefGuard(t *testing.T) {
	clearBTABEnv(t)
	out, err := runCmd(t, "completion", "zsh")
	if err != nil {
		t.Fatalf("completion zsh: %v", err)
	}
	first, _, _ := strings.Cut(out, "\n")
	if !strings.Contains(first, "compdef") || !strings.Contains(first, "compinit") {
		t.Fatalf("first line should bootstrap compdef, got: %q", first)
	}
}

func TestCompletionZshSourcedInBareShell(t *testing.T) {
	clearBTABEnv(t)
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not installed")
	}
	script, err := runCmd(t, "completion", "zsh")
	if err != nil {
		t.Fatalf("completion zsh: %v", err)
	}
	path := filepath.Join(t.TempDir(), "btab.zsh")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	// -f skips rc files, i.e. exactly the case where compinit never ran.
	cmd := exec.Command(zsh, "-f", "-c", "source "+path+" || exit 1; whence -w _btab && whence -w compdef")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sourcing the zsh completion failed: %v\n%s", err, out)
	} else if !strings.Contains(string(out), "_btab: function") {
		t.Fatalf("completion function not defined: %s", out)
	}
}

// The printed bash one-liner must actually register the completion, including
// on macOS's ancient bash 3.2 where `source <(...)` silently does nothing.
func TestCompletionBashOneLinerWorks(t *testing.T) {
	clearBTABEnv(t)
	out, err := runCmd(t, "completion", "bash")
	if err != nil {
		t.Fatalf("completion bash: %v", err)
	}
	path := filepath.Join(t.TempDir(), "btab.bash")
	if err := os.WriteFile(path, []byte(out), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, sh := range []string{"bash", "/bin/bash"} {
		bin, err := exec.LookPath(sh)
		if err != nil {
			continue
		}
		cmd := exec.Command(bin, "--norc", "-c", "eval \"$(cat "+path+")\" && complete -p btab")
		got, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(got), "__start_btab") {
			t.Fatalf("%s: completion not registered: %v\n%s", bin, err, got)
		}
	}
}
