package cli

import (
	"fmt"
	"os"

	"browser-tab/internal/config"
	"browser-tab/internal/store"

	"github.com/spf13/cobra"
)

func initCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "初始化数据库（建库建表）",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			root := cmd.Root()
			dbFlag, _ := root.Flags().GetString("db")
			cfgFlag, _ := root.Flags().GetString("config")
			cfg, err := config.Load(dbFlag, cfgFlag)
			if err != nil {
				return err
			}
			existed := fileExists(cfg.DBPath)
			st, err := store.Open(cfg.DBPath)
			if err != nil {
				return err
			}
			if err := st.Close(); err != nil {
				return err
			}
			if existed {
				fmt.Fprintf(cmd.OutOrStdout(), "数据库已存在: %s\n", cfg.DBPath)
			} else {
				fmt.Fprintf(cmd.OutOrStdout(), "数据库已初始化: %s\n", cfg.DBPath)
			}
			return nil
		},
	}
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
