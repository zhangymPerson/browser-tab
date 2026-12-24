package cli

import (
	"fmt"
	"os"
	"strconv"

	"browser-tab/internal/config"

	"github.com/spf13/cobra"
)

// Version is the btab version, overridable at build time via
// -ldflags "-X browser-tab/internal/cli.Version=...".
var Version = "0.1.0-dev"

// BuildCommit and BuildTime are injected by the justfile at build time
// (short git hash / build timestamp in the build machine's local time
// zone, formatted "YYYY-MM-DD hh:mm:ss"). Empty when built via go run.
var (
	BuildCommit = ""
	BuildTime   = ""
)

// versionLine formats the full version string: version plus optional
// build commit and build time, e.g.
//
//	btab v0.1.0 (commit: abc1234, built: 2026-12-23 19:50:17)
func versionLine() string {
	line := "btab " + Version
	if BuildCommit != "" {
		line += " (commit: " + BuildCommit
		if BuildTime != "" {
			line += ", built: " + BuildTime
		}
		line += ")"
	}
	return line
}

// NewRootCmd builds the btab root command with its persistent flags and
// subcommands. Errors are silenced here; Execute prints them to stderr.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "btab",
		Short:         "从粘贴内容中提取链接，存入本地库，随时检索与打开",
		Version:       Version,
		SilenceErrors: true,
		SilenceUsage:  true,
	}

	root.PersistentFlags().String("db", "", "SQLite 数据库路径（默认：平台标准路径）")
	root.PersistentFlags().String("config", "", "配置文件路径（默认：~/.config/btab/config.toml）")
	// Own completion command so unknown shells error cleanly instead
	// of silently printing help (cobra's default does the latter).
	root.CompletionOptions.DisableDefaultCmd = true

	root.AddCommand(versionCmd())
	root.SetVersionTemplate("{{print " + strconv.Quote(versionLine()) + "}}\n")
	root.AddCommand(configCmd())
	root.AddCommand(llmCmd())
	root.AddCommand(initCmd())
	root.AddCommand(addCmd())
	root.AddCommand(extractCmd())
	root.AddCommand(listCmd())
	root.AddCommand(rmCmd())
	root.AddCommand(tagCmd())
	root.AddCommand(alterCmd())
	root.AddCommand(searchCmd())
	root.AddCommand(openCmd())
	root.AddCommand(statsCmd())
	root.AddCommand(importCmd())
	root.AddCommand(exportCmd())
	root.AddCommand(completionCmd())
	return root
}

// loadConfig resolves the effective configuration from the persistent
// --db / --config flags.
func loadConfig(cmd *cobra.Command) (*config.Config, error) {
	root := cmd.Root()
	db, _ := root.Flags().GetString("db")
	cfgPath, _ := root.Flags().GetString("config")
	return config.Load(db, cfgPath)
}

func versionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "打印版本号（含构建 commit 与时间）",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprintln(cmd.OutOrStdout(), versionLine())
		},
	}
}

// Execute runs the root command with os.Args[1:] and returns a process
// exit code (0 success, 1 error). Errors go to stderr.
func Execute() int {
	root := NewRootCmd()
	root.SetArgs(os.Args[1:])
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}
