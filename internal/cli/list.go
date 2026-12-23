package cli

import (
	"errors"
	"strings"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
	"browser-tab/internal/tui"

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
			interactive, _ := cmd.Flags().GetBool("interactive")
			if interactive {
				if !tui.IsInteractive() {
					return errors.New("list -i 需要在终端中运行")
				}
				picked, err := tui.PickLinks(links)
				if err != nil {
					return err
				}
				return printLinks(cmd.OutOrStdout(), []model.LinkWithTags{picked}, false)
			}
			return printLinks(cmd.OutOrStdout(), links, jsonOut)
		},
	}
	c.Flags().String("sort", "freq", "排序方式: freq|recent|alpha")
	c.Flags().String("tag", "", "只显示带该标签的链接")
	c.Flags().BoolP("interactive", "i", false, "交互模式：模糊选择一条链接")
	c.Flags().Bool("json", false, "以 JSON 数组输出")
	return c
}
