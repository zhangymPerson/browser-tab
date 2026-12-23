package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"browser-tab/internal/store"

	"github.com/spf13/cobra"
)

func tagCmd() *cobra.Command {
	c := &cobra.Command{
		Use:     "tag <id> <add|rm|list> [标签...]",
		Aliases: []string{"t"},
		Short:   "管理链接标签",
		Args:    cobra.MinimumNArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil {
				return fmt.Errorf("无效的 ID: %q", args[0])
			}
			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			st, err := store.Open(cfg.DBPath)
			if err != nil {
				return err
			}
			defer st.Close()

			switch args[1] {
			case "add":
				if len(args) < 3 {
					return errors.New("tag add 需要至少一个标签")
				}
				if err := st.TagAdd(id, args[2:]); err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "已添加标签: %s\n", strings.Join(args[2:], ", "))
			case "rm":
				if len(args) < 3 {
					return errors.New("tag rm 需要至少一个标签")
				}
				n, err := st.TagRemove(id, args[2:])
				if err != nil {
					return err
				}
				fmt.Fprintf(cmd.OutOrStdout(), "已移除 %d 个标签映射\n", n)
			case "list":
				if len(args) != 2 {
					return errors.New("tag list 不需要额外参数")
				}
				tags, err := st.Tags(id)
				if err != nil {
					return err
				}
				if len(tags) == 0 {
					fmt.Fprintln(cmd.OutOrStdout(), "(无标签)")
					return nil
				}
				for _, t := range tags {
					fmt.Fprintln(cmd.OutOrStdout(), t)
				}
			default:
				return fmt.Errorf("未知操作: %q（支持 add/rm/list）", args[1])
			}
			return nil
		},
	}
	return c
}
