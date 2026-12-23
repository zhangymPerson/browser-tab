package cli

import (
	"fmt"

	"browser-tab/internal/store"

	"github.com/spf13/cobra"
)

func statsCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "stats",
		Short: "显示数据库统计",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			st, err := store.Open(cfg.DBPath)
			if err != nil {
				return err
			}
			defer st.Close()

			s, err := st.Stats()
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "链接 %d 条，标签 %d 个，提取记录 %d 次\n", s.Links, s.Tags, s.Extractions)
			if len(s.Top) > 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "最高频 TOP 5:")
				for i, l := range s.Top {
					fmt.Fprintf(cmd.OutOrStdout(), "%d. %s (freq=%d)\n", i+1, l.URL, l.Freq)
				}
			}
			return nil
		},
	}
}
