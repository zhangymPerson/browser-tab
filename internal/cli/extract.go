package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	"browser-tab/internal/extract"

	"github.com/spf13/cobra"
)

func extractCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "extract [文本|-]",
		Short: "只提取链接，不写入数据库",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			text, err := readInput(cmd, args, "未提供文本，且 stdin 是终端（交互输入将在后续版本提供），请改用 btab extract \"<文本>\" 或管道输入")
			if err != nil {
				return err
			}
			text = strings.TrimSpace(text)
			extracted := extract.Extract(text)
			jsonOut, _ := cmd.Flags().GetBool("json")
			if jsonOut {
				b, err := json.MarshalIndent(extracted, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(cmd.OutOrStdout(), string(b))
				return nil
			}
			for _, e := range extracted {
				fmt.Fprintln(cmd.OutOrStdout(), e.URL)
			}
			return nil
		},
	}
	c.Flags().Bool("json", false, "以 JSON 数组输出提取结果")
	return c
}
