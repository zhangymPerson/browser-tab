package cli

import (
	"encoding/json"
	"fmt"
	"strings"
	"text/tabwriter"

	"browser-tab/internal/store"

	"github.com/spf13/cobra"
)

func listCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "list",
		Short: "列出链接（默认按使用频次优先）",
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

			sortFlag, _ := cmd.Flags().GetString("sort")
			tag, _ := cmd.Flags().GetString("tag")
			tag = strings.ToLower(strings.TrimSpace(tag))
			jsonOut, _ := cmd.Flags().GetBool("json")

			links, err := st.List(sortFlag, tag)
			if err != nil {
				return err
			}
			if jsonOut {
				b, err := json.MarshalIndent(links, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(b))
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
			fmt.Fprintln(w, "ID\tURL\tTITLE\tTAGS\tFREQ\tSEEN\tLAST_ACCESSED")
			for _, l := range links {
				last := l.LastAccessedAt
				if last == "" {
					last = "-"
				}
				fmt.Fprintf(w, "%d\t%s\t%s\t%s\t%d\t%d\t%s\n",
					l.ID, l.URL, l.Title, strings.Join(l.Tags, ","), l.Freq, l.SeenCount, last)
			}
			return w.Flush()
		},
	}
	c.Flags().String("sort", "freq", "排序方式: freq|recent|alpha")
	c.Flags().String("tag", "", "只显示带该标签的链接")
	c.Flags().Bool("json", false, "以 JSON 数组输出")
	return c
}
