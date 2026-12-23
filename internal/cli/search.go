package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
	"browser-tab/internal/tui"

	"github.com/spf13/cobra"
)

func searchCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "search [关键字]",
		Short: "检索链接（url/标题/域名/标签，频次优先）",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			st, err := store.Open(cfg.DBPath)
			if err != nil {
				return err
			}
			defer st.Close()

			tag, _ := cmd.Flags().GetString("tag")
			limit, _ := cmd.Flags().GetInt("limit")
			jsonOut, _ := cmd.Flags().GetBool("json")

			// No query: on a TTY, let the user fuzzy-pick from the whole
			// library; otherwise it is an error.
			if len(args) == 0 {
				if !tui.IsInteractive() {
					return errors.New("search 需要查询词；在终端中可直接交互选择，非终端请提供 btab search \"<关键字>\"")
				}
				all, err := st.List("freq", tag)
				if err != nil {
					return err
				}
				picked, err := tui.PickLinks(all)
				if err != nil {
					return err
				}
				return printLinks(cmd.OutOrStdout(), []model.LinkWithTags{picked}, false)
			}

			k := args[0]
			links, err := st.Search(k, tag, limit)
			if err != nil {
				return err
			}
			return printLinks(cmd.OutOrStdout(), links, jsonOut)
		},
	}
	c.Flags().String("tag", "", "只检索带该标签的链接")
	c.Flags().Int("limit", 20, "返回条数上限（0 表示不限制）")
	c.Flags().Bool("json", false, "以 JSON 数组输出")
	return c
}

// printLinks renders links as a table or a JSON array.
func printLinks(w io.Writer, links []model.LinkWithTags, jsonOut bool) error {
	if jsonOut {
		b, err := json.MarshalIndent(links, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(w, string(b))
		return nil
	}
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tURL\tTITLE\tTAGS\tFREQ\tSEEN\tLAST_ACCESSED")
	for _, l := range links {
		last := l.LastAccessedAt
		if last == "" {
			last = "-"
		}
		fmt.Fprintf(tw, "%d\t%s\t%s\t%s\t%d\t%d\t%s\n",
			l.ID, l.URL, l.Title, strings.Join(l.Tags, ","), l.Freq, l.SeenCount, last)
	}
	return tw.Flush()
}
