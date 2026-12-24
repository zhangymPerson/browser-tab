package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
	"browser-tab/internal/tui"

	"github.com/spf13/cobra"
)

func searchCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "search [关键字...]",
		Short: "检索链接（url/标题/域名/标签，频次优先）",
		Long:  "检索链接（url/标题/域名/标签，频次优先）。\n\n多个关键字用空格分隔，表示“同时包含”这些词（每个词都是一次模糊匹配），\n例如 btab search go doc 只会返回同时命中 go 和 doc 的链接。",
		// Space-separated terms are one AND query (fzf style).
		Args: cobra.ArbitraryArgs,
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

			k := strings.Join(args, " ")
			all, err := st.List("freq", tag)
			if err != nil {
				return err
			}
			ranked := tui.RankLinks(k, all)
			if limit > 0 && len(ranked) > limit {
				ranked = ranked[:limit]
			}
			return printRankedLinks(cmd.OutOrStdout(), k, ranked, jsonOut)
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
	rows := make([][]string, 0, len(links))
	for _, l := range links {
		last := l.LastAccessedAt
		if last == "" {
			last = "-"
		}
		rows = append(rows, []string{
			strconv.FormatInt(l.ID, 10), l.URL, l.Title, strings.Join(l.Tags, ","),
			strconv.FormatInt(l.Freq, 10), strconv.FormatInt(l.SeenCount, 10), last,
		})
	}
	return writeTable(w,
		[]string{"ID", "URL", "TITLE", "TAGS", "FREQ", "SEEN", "LAST_ACCESSED"},
		rows, []tableFlex{{col: 1, weight: 4}, {col: 2, weight: 3}, {col: 3, weight: 2}}, outputWidth(w))
}

// printRankedLinks renders fuzzy search results (ranked by match score,
// best first) with an extra MATCH column showing the fuzzy score. JSON
// output keeps the stable LinkWithTags shape.
func printRankedLinks(w io.Writer, query string, ranked []tui.RankedLink, jsonOut bool) error {
	if jsonOut {
		links := make([]model.LinkWithTags, len(ranked))
		for i, r := range ranked {
			links[i] = r.Link
		}
		b, err := json.MarshalIndent(links, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(w, string(b))
		return nil
	}
	rows := make([][]string, 0, len(ranked))
	for _, r := range ranked {
		l := r.Link
		last := l.LastAccessedAt
		if last == "" {
			last = "-"
		}
		match := "-"
		if query != "" {
			// sahilm/fuzzy scores may go negative from gap penalties; the
			// ranking already used the raw score, so clamp for display only.
			if r.Score < 0 {
				match = "0"
			} else {
				match = strconv.Itoa(r.Score)
			}
		}
		rows = append(rows, []string{
			strconv.FormatInt(l.ID, 10), l.URL, l.Title, match,
			strings.Join(l.Tags, ","), strconv.FormatInt(l.Freq, 10), strconv.FormatInt(l.SeenCount, 10), last,
		})
	}
	return writeTable(w,
		[]string{"ID", "URL", "TITLE", "MATCH", "TAGS", "FREQ", "SEEN", "LAST_ACCESSED"},
		rows, []tableFlex{{col: 1, weight: 4}, {col: 2, weight: 3}, {col: 4, weight: 2}}, outputWidth(w))
}
