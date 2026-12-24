package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"browser-tab/internal/extract"
	"browser-tab/internal/llm"
	"browser-tab/internal/model"

	"github.com/spf13/cobra"
)

func extractCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "extract [文本|-]",
		Short: "只提取链接，不写入数据库",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			cfg.NoLLM, _ = cmd.Flags().GetBool("no-llm")
			jsonOut, _ := cmd.Flags().GetBool("json")

			text, err := readInput(cmd, args, "未提供文本，且 stdin 是终端（交互输入将在后续版本提供），请改用 btab extract \"<文本>\" 或管道输入")
			if err != nil {
				return err
			}
			text = strings.TrimSpace(text)

			// LLM mode enriches each link with a title and tags; failures
			// degrade to the regex extractor (FR-2). extract never writes
			// the database, so the privacy notice is shown per run.
			mode := "regex"
			var llmItems []model.LLMLink
			if llm.Enabled(cfg.LLMAPIKey, cfg.NoLLM) {
				client := llm.New(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMTimeout)
				resp, err := client.ExtractLinks(context.Background(), text)
				// Status goes to stderr so --json on stdout stays clean.
				switch {
				case err == nil && len(resp.Links) > 0:
					mode = "llm"
					llmItems = resp.Links
					fmt.Fprintf(cmd.ErrOrStderr(),
						"LLM 已启用：粘贴内容将发送到 %s 用于提取链接与打标签；如需完全离线，请使用 --no-llm\n",
						cfg.LLMBaseURL)
					fmt.Fprintf(cmd.ErrOrStderr(), "LLM 解析成功（%s）：%d 条链接\n", cfg.LLMModel, len(resp.Links))
				case err != nil:
					fmt.Fprintf(cmd.ErrOrStderr(), "LLM 解析失败（%v），已用正则模式\n", err)
				default:
					fmt.Fprintln(cmd.ErrOrStderr(), "LLM 解析失败（未返回任何链接），已用正则模式")
				}
			}

			if mode == "llm" {
				type llmOut struct {
					URL   string   `json:"url"`
					Title string   `json:"title"`
					Tags  []string `json:"tags"`
					Note  string   `json:"note"`
				}
				var items []llmOut
				for _, l := range llmItems {
					e, err := extract.NormalizeLoose(l.URL)
					if err != nil {
						continue
					}
					items = append(items, llmOut{
						URL: e.URL, Title: l.Title, Tags: normalizeTags(l.Tags), Note: l.Note,
					})
				}
				if jsonOut {
					b, err := json.MarshalIndent(items, "", "  ")
					if err != nil {
						return err
					}
					fmt.Fprintln(cmd.OutOrStdout(), string(b))
					return nil
				}
				for _, it := range items {
					line := it.URL
					if it.Title != "" {
						line += " (" + it.Title + ")"
					}
					if len(it.Tags) > 0 {
						line += " [" + strings.Join(it.Tags, ", ") + "]"
					}
					fmt.Fprintln(cmd.OutOrStdout(), line)
				}
				return nil
			}

			extracted := extract.Extract(text)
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
	c.Flags().Bool("no-llm", false, "强制离线，不使用 LLM")
	return c
}
