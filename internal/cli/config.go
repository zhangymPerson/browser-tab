package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"browser-tab/internal/config"

	"github.com/spf13/cobra"
)

func configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "查看与管理配置",
	}
	cmd.AddCommand(configShowCmd())
	cmd.AddCommand(configSampleCmd())
	cmd.AddCommand(configInitCmd())
	cmd.AddCommand(configPathCmd())
	return cmd
}

func configShowCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "show",
		Short: "打印生效配置（API Key 脱敏）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := cmd.Root()
			dbFlag, _ := root.Flags().GetString("db")
			cfgFlag, _ := root.Flags().GetString("config")
			cfg, err := config.Load(dbFlag, cfgFlag)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "db:\t\t%s\n", cfg.DBPath)
			fmt.Fprintf(out, "config_file:\t%s\n", cfg.ConfigFile)
			fmt.Fprintf(out, "llm_base_url:\t%s\n", cfg.LLMBaseURL)
			fmt.Fprintf(out, "llm_api_key:\t%s\n", maskAPIKey(cfg.LLMAPIKey))
			fmt.Fprintf(out, "llm_model:\t%s\n", cfg.LLMModel)
			fmt.Fprintf(out, "llm_timeout:\t%s\n", cfg.LLMTimeout)
			return nil
		},
	}
}

// configSampleCmd prints the annotated sample config to stdout, so users
// can save it directly: btab config sample > ~/.config/btab/config.toml.
func configSampleCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "sample",
		Short: "打印配置样例（含注释，可重定向保存）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			fmt.Fprint(cmd.OutOrStdout(), config.Sample)
			return nil
		},
	}
}

// configInitCmd writes the sample config to a target path (default: the
// resolved config path). Existing files are refused unless --force.
func configInitCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "init [路径]",
		Short: "写入配置样例到目标路径（默认配置路径）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := ""
			if len(args) == 1 {
				path = args[0]
			}
			if path == "" {
				root := cmd.Root()
				cfgFlag, _ := root.Flags().GetString("config")
				if cfgFlag != "" {
					path = cfgFlag
				}
			}
			if path == "" {
				p, err := config.DefaultConfigPath()
				if err != nil {
					return err
				}
				path = p
			}
			if _, err := os.Stat(path); err == nil {
				force, _ := cmd.Flags().GetBool("force")
				if !force {
					return fmt.Errorf("配置文件已存在: %s（使用 --force 覆盖）", path)
				}
			}
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(path, []byte(config.Sample), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "已写入配置样例到 %s\n", path)
			return nil
		},
	}
	c.Flags().Bool("force", false, "覆盖已存在的配置文件")
	return c
}

// configPathCmd prints the resolved config file path (bat --config-file
// style), so users know where to put their config.
func configPathCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "path",
		Short: "打印配置文件路径",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := cmd.Root()
			p, _ := root.Flags().GetString("config")
			if p == "" {
				p = os.Getenv("BTAB_CONFIG")
			}
			if p == "" {
				pp, err := config.DefaultConfigPath()
				if err != nil {
					return err
				}
				p = pp
			}
			fmt.Fprintln(cmd.OutOrStdout(), p)
			return nil
		},
	}
}

// maskAPIKey redacts an API key for display: keep the first 3 characters
// plus "***", or "(未设置)" when empty.
func maskAPIKey(k string) string {
	if k == "" {
		return "(未设置)"
	}
	if len(k) <= 3 {
		return "***"
	}
	return k[:3] + "***"
}
