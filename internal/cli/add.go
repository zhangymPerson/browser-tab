package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"browser-tab/internal/config"
	"browser-tab/internal/extract"
	"browser-tab/internal/model"
	"browser-tab/internal/store"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// readInput resolves the text to process: a positional arg, "-", or piped
// stdin. When no arg is given and stdin is a terminal, the interactive
// textarea lands in Task 8; for now that is an error.
func readInput(cmd *cobra.Command, args []string, interactiveErr string) (string, error) {
	if len(args) == 1 && args[0] != "-" {
		return args[0], nil
	}
	if term.IsTerminal(int(os.Stdin.Fd())) {
		return "", errors.New(interactiveErr)
	}
	b, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func addCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "add [文本|-]",
		Short: "提取并保存链接到数据库",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			root := cmd.Root()
			dbFlag, _ := root.Flags().GetString("db")
			cfgFlag, _ := root.Flags().GetString("config")
			cfg, err := config.Load(dbFlag, cfgFlag)
			if err != nil {
				return err
			}
			cfg.NoLLM, _ = cmd.Flags().GetBool("no-llm")

			text, err := readInput(cmd, args, "未提供文本，且 stdin 是终端（交互输入将在后续版本提供），请改用 btab add \"<文本>\" 或管道输入")
			if err != nil {
				return err
			}
			text = strings.TrimSpace(text)
			if text == "" {
				fmt.Fprintln(cmd.ErrOrStderr(), "未提取到任何链接（空输入）")
				return nil
			}
			extracted := extract.Extract(text)
			if len(extracted) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), "未提取到任何链接")
				return nil
			}

			tags, _ := cmd.Flags().GetStringSlice("tag")
			title, _ := cmd.Flags().GetString("title")
			note, _ := cmd.Flags().GetString("note")

			st, err := store.Open(cfg.DBPath)
			if err != nil {
				return err
			}
			defer st.Close()

			var inserted, updated int64
			var ids []int64
			for _, e := range extracted {
				l := model.Link{
					URL:    e.URL,
					RawURL: e.Raw,
					Scheme: e.Scheme,
					Host:   e.Host,
					Title:  title,
					Note:   note,
					Origin: "manual",
				}
				if e.Port != 0 {
					p := e.Port
					l.Port = &p
				}
				id, ins, err := st.UpsertLink(l)
				if err != nil {
					return err
				}
				if ins {
					inserted++
				} else {
					updated++
				}
				ids = append(ids, id)
			}
			for _, id := range ids {
				if err := st.AddTags(id, tags); err != nil {
					return err
				}
			}
			_ = st.RecordExtraction(model.Extraction{
				Source: "add", Mode: "regex", InputLen: len(text), LinkCount: len(extracted),
			})

			var b strings.Builder
			fmt.Fprintf(&b, "入库 %d 条，其中新增 %d 条 / 更新 %d 条", len(extracted), inserted, updated)
			if len(tags) > 0 {
				fmt.Fprintf(&b, "，tags: %s", strings.Join(tags, ", "))
			}
			fmt.Fprintln(cmd.OutOrStdout(), b.String())
			return nil
		},
	}
	c.Flags().Bool("no-llm", false, "强制离线，不使用 LLM（当前版本无效果，保留给后续里程碑）")
	c.Flags().StringSlice("tag", nil, "标签，可多次指定（--tag a --tag b）")
	c.Flags().String("title", "", "标题")
	c.Flags().String("note", "", "备注")
	return c
}
