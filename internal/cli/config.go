package cli

import (
	"fmt"

	"browser-tab/internal/config"

	"github.com/spf13/cobra"
)

func configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "查看配置",
	}
	cmd.AddCommand(configShowCmd())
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
