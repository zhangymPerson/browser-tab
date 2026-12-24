package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"browser-tab/internal/extract"
	"browser-tab/internal/llm"
	"browser-tab/internal/model"
	"browser-tab/internal/store"
	"browser-tab/internal/tui"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// readInput resolves the text to process: a positional arg, "-", or piped
// stdin. When no arg is given and stdin is a terminal, an interactive
// error is returned (used by extract; add has its own interactive path).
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

// addInput resolves the text for `btab add`: a positional arg, explicit
// "-" (stdin), gum-style interactive prompts on a TTY, or piped stdin.
// A non-TTY stdin that provides nothing at all is an error.
func addInput(cmd *cobra.Command, args []string) (string, error) {
	if len(args) == 1 && args[0] != "-" {
		return args[0], nil
	}
	if len(args) == 1 { // "-" : explicit stdin, regardless of TTY
		b, err := io.ReadAll(cmd.InOrStdin())
		return string(b), err
	}
	if tui.IsInteractive() {
		single, _ := cmd.Flags().GetBool("input")
		if single {
			return tui.PromptSingleLine("粘贴一个链接，回车确认")
		}
		return tui.PromptMultiline("粘贴文本（含链接），Ctrl+D 或 Esc 确认")
	}
	b, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return "", err
	}
	if len(b) == 0 {
		return "", errors.New("未提供文本且 stdin 非终端（无法交互输入），请用 btab add \"<文本>\" 或管道输入")
	}
	return string(b), nil
}

func addCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "add [文本|-]",
		Short: "提取并保存链接到数据库",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			cfg.NoLLM, _ = cmd.Flags().GetBool("no-llm")

			text, err := addInput(cmd, args)
			if err != nil {
				return err
			}
			text = strings.TrimSpace(text)
			if text == "" {
				fmt.Fprintln(cmd.ErrOrStderr(), "未提取到任何链接（空输入）")
				return nil
			}

			tags, _ := cmd.Flags().GetStringSlice("tag")
			title, _ := cmd.Flags().GetString("title")
			note, _ := cmd.Flags().GetString("note")

			// LLM extraction with automatic regex fallback (FR-2). The
			// core flow must never fail because the LLM did; llmNote carries
			// the reason so the summary can say why regex mode was used.
			mode := "regex"
			llmUsed := false
			llmNote := ""
			var llmItems []model.LLMLink
			if llm.Enabled(cfg.LLMAPIKey, cfg.NoLLM) {
				client := llm.New(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMTimeout)
				resp, err := client.ExtractLinks(context.Background(), text)
				switch {
				case err != nil:
					llmNote = fmt.Sprintf("LLM 解析失败（%v），已用正则模式", err)
				case len(resp.Links) == 0:
					llmNote = "LLM 解析失败（未返回任何链接），已用正则模式"
				default:
					mode = "llm"
					llmUsed = true
					llmItems = resp.Links
				}
			} else if cfg.NoLLM {
				llmNote = "LLM 未启用（--no-llm），使用正则模式"
			} else {
				llmNote = "LLM 未启用（未配置 llm_api_key），使用正则模式"
			}

			// Build the candidate list: LLM results normalized, or the
			// regex extractor as fallback.
			type candidate struct {
				e    extract.Extracted
				item *model.LLMLink
			}
			var cands []candidate
			skipped := 0
			if mode == "llm" {
				for i := range llmItems {
					e, err := extract.NormalizeLoose(llmItems[i].URL)
					if err != nil {
						skipped++
						continue
					}
					cands = append(cands, candidate{e, &llmItems[i]})
				}
			} else {
				for _, e := range extract.Extract(text) {
					cands = append(cands, candidate{e, nil})
				}
			}
			if len(cands) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), "未提取到任何链接")
				return nil
			}

			st, err := store.Open(cfg.DBPath)
			if err != nil {
				return err
			}
			defer st.Close()

			if llmUsed {
				if shown, _ := st.GetMeta("llm_notice_shown"); shown == "" {
					fmt.Fprintf(cmd.ErrOrStderr(),
						"LLM 已启用：粘贴内容将发送到 %s 用于提取链接与打标签；如需完全离线，请使用 --no-llm\n",
						cfg.LLMBaseURL)
					_ = st.SetMeta("llm_notice_shown", "1")
				}
			}

			var inserted, updated int64
			var ids []int64
			for _, c := range cands {
				l := model.Link{
					URL:    c.e.URL,
					RawURL: c.e.Raw,
					Scheme: c.e.Scheme,
					Host:   c.e.Host,
					Title:  title,
					Note:   note,
					Origin: "manual",
				}
				if c.item != nil {
					l.RawURL = c.item.URL
					l.Title = c.item.Title
					l.Note = c.item.Note
				}
				if c.e.Port != 0 {
					p := c.e.Port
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
				if c.item != nil {
					if err := st.TagAddAs(id, normalizeTags(c.item.Tags), store.TagSourceAI); err != nil {
						return err
					}
					if err := st.MarkAIAnalyzed(id); err != nil {
						return err
					}
				}
			}
			for _, id := range ids {
				if err := st.AddTags(id, tags); err != nil {
					return err
				}
			}
			_ = st.RecordExtraction(model.Extraction{
				Source: "add", Mode: mode, InputLen: len(text), LinkCount: len(cands),
			})

			// Report what the LLM contributed: on success, one block per
			// link so the parsed title/tags are visible before saving is
			// summarized; otherwise the single-line reason for regex mode.
			out := cmd.OutOrStdout()
			if mode == "llm" {
				fmt.Fprintf(out, "LLM 解析成功（%s）：%d 条链接\n", cfg.LLMModel, len(cands))
				n := 0
				for _, c := range cands {
					if c.item == nil {
						continue
					}
					n++
					fmt.Fprintf(out, "  %d. %s\n", n, c.e.URL)
					fmt.Fprintf(out, "     标题: %s\n", orNone(c.item.Title))
					fmt.Fprintf(out, "     标签: %s\n", orNone(strings.Join(normalizeTags(c.item.Tags), ", ")))
					if note := strings.TrimSpace(c.item.Note); note != "" {
						fmt.Fprintf(out, "     备注: %s\n", note)
					}
				}
				if skipped > 0 {
					fmt.Fprintf(out, "  （另有 %d 条链接无效，已跳过）\n", skipped)
				}
			} else {
				fmt.Fprintln(out, llmNote)
			}

			var b strings.Builder
			fmt.Fprintf(&b, "入库 %d 条，其中新增 %d 条 / 更新 %d 条", len(cands), inserted, updated)
			if skipped > 0 {
				fmt.Fprintf(&b, "（跳过 %d 条无效）", skipped)
			}
			if len(tags) > 0 {
				fmt.Fprintf(&b, "，tags: %s", strings.Join(tags, ", "))
			}
			fmt.Fprintln(out, b.String())
			return nil
		},
	}
	c.Flags().Bool("no-llm", false, "强制离线，不使用 LLM")
	c.Flags().Bool("input", false, "交互模式：单行输入（gum input 式）")
	c.Flags().StringSlice("tag", nil, "标签，可多次指定（--tag a --tag b）")
	c.Flags().String("title", "", "标题")
	c.Flags().String("note", "", "备注")
	return c
}
