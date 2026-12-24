package cli

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"browser-tab/internal/config"
	"browser-tab/internal/llm"
	"browser-tab/internal/model"
	"browser-tab/internal/store"
	"browser-tab/internal/tui"

	"github.com/spf13/cobra"
)

// Interactive hooks, as variables so tests can drive the whole flow without
// a terminal (same trick as openURL).
var (
	promptLine    = tui.PromptSingleLine
	promptValue   = tui.PromptSingleLineValue
	pickLink      = tui.PickLinks
	isInteractive = tui.IsInteractive
)

func alterCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "alter [id|关键字...]",
		Short: "修改链接的标题与标签（配了 LLM 就用自然语言改）",
		Long: `修改链接的标题与标签。

先按关键字（多个关键字用空格分隔）模糊查找，再在终端里选中要改的那条；
配置了 LLM 时用一句话描述修改要求即可（如「标题改成 Go 官方文档，删掉 go，
加个 docs」），没有 LLM 时逐项手动输入（预填当前值，回车保持不变，Esc 取消）。

也可以完全非交互地改：
  btab alter 12 --title "Go 官方文档"
  btab alter 12 --add-tags go,docs --rm-tags 旧标签`,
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

			lw, err := alterTarget(cmd, st, args)
			if err != nil {
				return err
			}

			opts := alterOptions{}
			opts.noLLM, _ = cmd.Flags().GetBool("no-llm")
			if cmd.Flags().Changed("title") {
				opts.title, _ = cmd.Flags().GetString("title")
				opts.titleSet = true
			}
			opts.addTags, _ = cmd.Flags().GetString("add-tags")
			opts.rmTags, _ = cmd.Flags().GetString("rm-tags")
			opts.timeout, _ = cmd.Flags().GetDuration("timeout")
			return alterEdit(cmd, st, cfg, lw, opts)
		},
	}
	c.Flags().String("title", "", "直接设置标题（非交互）")
	c.Flags().String("add-tags", "", "追加标签，逗号分隔（非交互）")
	c.Flags().String("rm-tags", "", "删除标签，逗号分隔（非交互）")
	c.Flags().Bool("no-llm", false, "即使配置了 LLM 也手动输入")
	c.Flags().Duration("timeout", 0, "本次 LLM 调用超时（默认取配置 llm_timeout，慢网关可临时调大，如 2m）")
	return c
}

// alterOptions are the alter knobs resolved from flags.
type alterOptions struct {
	title    string
	titleSet bool
	addTags  string
	rmTags   string
	noLLM    bool
	// timeout overrides cfg.LLMTimeout for this run (0 = use the config).
	timeout time.Duration
}

// alterTarget resolves which link to edit: a numeric arg is an id, otherwise
// the args form one search query and the user picks from the matches.
func alterTarget(cmd *cobra.Command, st *store.Store, args []string) (model.LinkWithTags, error) {
	if len(args) == 1 {
		if id, err := strconv.ParseInt(args[0], 10, 64); err == nil {
			return st.Get(id)
		}
	}
	all, err := st.List("freq", "")
	if err != nil {
		return model.LinkWithTags{}, err
	}
	query := strings.Join(args, " ")
	if query != "" {
		all = tui.RankedLinks(query, all)
		if len(all) == 0 {
			return model.LinkWithTags{}, fmt.Errorf("未找到匹配的链接: %q", query)
		}
	}
	if !isInteractive() {
		return model.LinkWithTags{}, errors.New("alter 需要交互选择链接；非交互场景请用 btab alter <id> --title/--add-tags/--rm-tags")
	}
	return pickLink(all)
}

// alterEdit applies the edit. With flags it is non-interactive; otherwise it
// asks the LLM (natural language, with a confirmation) or, without an LLM,
// prompts for the title and tags one by one.
func alterEdit(cmd *cobra.Command, st *store.Store, cfg *config.Config, lw model.LinkWithTags, opts alterOptions) error {
	out := cmd.OutOrStdout()

	if opts.titleSet || opts.addTags != "" || opts.rmTags != "" {
		title := lw.Title
		if opts.titleSet {
			title = opts.title
		}
		tags := applyTagEdits(lw.Tags, parseTags(opts.addTags), parseTags(opts.rmTags))
		return applyAlter(cmd, st, lw, title, tags)
	}

	if !isInteractive() {
		return errors.New("alter 需要交互模式；非交互场景请用 --title、--add-tags、--rm-tags")
	}

	fmt.Fprintf(out, "#%d %s\n", lw.ID, lw.URL)
	fmt.Fprintf(out, "当前标题: %s\n", orNone(lw.Title))
	fmt.Fprintf(out, "当前标签: %s\n\n", orNone(strings.Join(lw.Tags, ", ")))

	if llm.Enabled(cfg.LLMAPIKey, opts.noLLM) {
		instruction, err := promptLine("用一句话说明要改什么，如：标题改成 Go 官方文档，删掉 go，加个 docs")
		if errors.Is(err, tui.ErrCanceled) {
			return canceled(cmd)
		}
		if err != nil {
			return err
		}
		instruction = strings.TrimSpace(instruction)
		if instruction == "" {
			return canceled(cmd)
		}
		title, tags, err := alterViaLLM(cmd, cfg, lw, instruction, opts.timeout)
		if err != nil {
			// Degrade to manual input instead of failing the whole edit.
			fmt.Fprintf(cmd.ErrOrStderr(), "LLM 修改失败（%v），改为手动输入（两处都回车即保持不变）\n", err)
		} else {
			fmt.Fprintln(out, "AI 建议:")
			printAlterDiff(out, lw, title, tags)
			ok, err := promptLine("确认应用？(Y/n)")
			if errors.Is(err, tui.ErrCanceled) {
				return canceled(cmd)
			}
			if err != nil {
				return err
			}
			switch strings.ToLower(strings.TrimSpace(ok)) {
			case "", "y", "yes":
				return applyAlter(cmd, st, lw, title, tags)
			default:
				return canceled(cmd)
			}
		}
	}

	title, err := promptValue("新标题（回车保持不变，清空则删除标题）", lw.Title)
	if errors.Is(err, tui.ErrCanceled) {
		return canceled(cmd)
	}
	if err != nil {
		return err
	}
	rawTags, err := promptValue("标签（逗号分隔，回车保持不变）", strings.Join(lw.Tags, ", "))
	if errors.Is(err, tui.ErrCanceled) {
		return canceled(cmd)
	}
	if err != nil {
		return err
	}
	return applyAlter(cmd, st, lw, title, parseTags(rawTags))
}

// alterViaLLM asks the model for the link's new title and tags.
func alterViaLLM(cmd *cobra.Command, cfg *config.Config, lw model.LinkWithTags, instruction string, timeout time.Duration) (string, []string, error) {
	if timeout <= 0 {
		timeout = cfg.LLMTimeout
	}
	client := llm.New(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, timeout)
	meta, err := client.EditLink(cmd.Context(), lw.URL, lw.Title, lw.Tags, instruction)
	if err != nil {
		return "", nil, err
	}
	title := strings.TrimSpace(meta.Title)
	if title == "" {
		title = lw.Title
	}
	// nil tags means "the model said nothing about tags": keep them. An
	// explicit empty array means the user asked to clear them.
	tags := lw.Tags
	if meta.Tags != nil {
		tags = normalizeTags(meta.Tags)
	}
	return title, tags, nil
}

// applyAlter writes the new title/tags and reports exactly what changed.
func applyAlter(cmd *cobra.Command, st *store.Store, lw model.LinkWithTags, title string, tags []string) error {
	title = strings.TrimSpace(title)
	added, removed := diffTags(lw.Tags, tags)
	if title == strings.TrimSpace(lw.Title) && len(added) == 0 && len(removed) == 0 {
		fmt.Fprintf(cmd.OutOrStdout(), "#%d 没有变化（标题和标签都未改动）\n", lw.ID)
		return nil
	}
	if title != strings.TrimSpace(lw.Title) {
		if err := st.UpdateTitle(lw.ID, title); err != nil {
			return err
		}
	}
	if len(added) > 0 || len(removed) > 0 {
		// Hand-curated tags are recorded as manual so a later `import
		// --reanalyze` refreshes only its own AI tags.
		if err := st.SetTagsAs(lw.ID, tags, store.TagSourceManual); err != nil {
			return err
		}
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "已更新 #%d %s\n", lw.ID, lw.URL)
	printAlterDiff(out, lw, title, tags)
	return nil
}

// printAlterDiff shows title/tag changes as old → new and +/- lines.
func printAlterDiff(out interface{ Write([]byte) (int, error) }, lw model.LinkWithTags, title string, tags []string) {
	if t := strings.TrimSpace(title); t != strings.TrimSpace(lw.Title) {
		fmt.Fprintf(out, "  标题: %s → %s\n", orNone(lw.Title), orNone(t))
	}
	added, removed := diffTags(lw.Tags, tags)
	if len(added) > 0 {
		fmt.Fprintf(out, "  + 标签: %s\n", strings.Join(added, ", "))
	}
	if len(removed) > 0 {
		fmt.Fprintf(out, "  - 标签: %s\n", strings.Join(removed, ", "))
	}
}

func canceled(cmd *cobra.Command) error {
	fmt.Fprintln(cmd.OutOrStdout(), "已取消")
	return nil
}

// applyTagEdits returns cur minus rm plus add, order preserved, deduplicated.
func applyTagEdits(cur, add, rm []string) []string {
	drop := make(map[string]bool, len(rm))
	for _, t := range rm {
		drop[t] = true
	}
	seen := make(map[string]bool, len(cur)+len(add))
	out := make([]string, 0, len(cur)+len(add))
	for _, t := range append(append([]string{}, cur...), add...) {
		if drop[t] || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// diffTags reports which tag names were added and removed, sorted.
func diffTags(old, new []string) (added, removed []string) {
	have := make(map[string]bool, len(old))
	for _, t := range old {
		have[t] = true
	}
	want := make(map[string]bool, len(new))
	for _, t := range new {
		want[t] = true
	}
	for _, t := range new {
		if !have[t] {
			added = append(added, t)
		}
	}
	for _, t := range old {
		if !want[t] {
			removed = append(removed, t)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}
