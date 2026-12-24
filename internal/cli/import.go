package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"browser-tab/internal/bookmark"
	"browser-tab/internal/config"
	"browser-tab/internal/extract"
	"browser-tab/internal/llm"
	"browser-tab/internal/model"
	"browser-tab/internal/store"

	"github.com/spf13/cobra"
)

// importParser reads bookmarks from a file path.
type importParser func(path string) ([]bookmark.Bookmark, error)

// parserFor maps a browser name to its parser. Firefox and Safari are
// added in a later task.
func parserFor(browser string) (importParser, error) {
	switch browser {
	case "chrome", "edge":
		return func(path string) ([]bookmark.Bookmark, error) {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			return bookmark.ParseChrome(data)
		}, nil
	case "firefox":
		return bookmark.ParseFirefox, nil
	case "safari":
		return func(path string) ([]bookmark.Bookmark, error) {
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, err
			}
			return bookmark.ParseSafari(data)
		}, nil
	}
	return nil, fmt.Errorf("未知浏览器: %q（支持 chrome/edge/firefox/safari）", browser)
}

// detectPath returns the auto-detected bookmark file for a browser, or "".
func detectPath(browser string) string {
	switch browser {
	case "chrome":
		return bookmark.DetectChromePath()
	case "edge":
		return bookmark.DetectEdgePath()
	case "firefox":
		return bookmark.DetectFirefoxPath()
	case "safari":
		return bookmark.DetectSafariPath()
	}
	return ""
}

func importCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "import <chrome|edge|firefox|safari> [书签文件路径]",
		Short: "导入浏览器书签（逐条 LLM 分析标题/标签，重复导入覆盖历史）",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			browser := args[0]
			parse, err := parserFor(browser)
			if err != nil {
				return err
			}
			path := ""
			if len(args) == 2 {
				path = args[1]
			}
			if path == "" {
				path = detectPath(browser)
				if path == "" {
					if want := bookmark.DefaultPath(browser); want != "" {
						return fmt.Errorf("未找到 %s 的书签文件（期望路径：%s，可能尚未安装或未登录该浏览器），可显式指定路径", browser, want)
					}
					return fmt.Errorf("未找到 %s 的书签文件，请显式指定路径", browser)
				}
			}
			bs, err := parse(path)
			if err != nil {
				return importReadError(browser, err)
			}

			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			opts := importOptions{}
			opts.dryRun, _ = cmd.Flags().GetBool("dry-run")
			opts.noLLM, _ = cmd.Flags().GetBool("no-llm")
			opts.keepTags, _ = cmd.Flags().GetBool("keep-tags")
			opts.reanalyze, _ = cmd.Flags().GetBool("reanalyze")
			opts.verbose, _ = cmd.Flags().GetBool("verbose")

			res, err := importBookmarks(cmd, cfg, browser, bs, opts)
			if err != nil {
				return err
			}
			return reportImport(cmd, res, opts)
		},
	}
	c.Flags().Bool("dry-run", false, "只预览将导入的数量，不写入数据库（也不调用 LLM）")
	c.Flags().Bool("no-llm", false, "强制离线：只保留浏览器原始标题，不做 LLM 分析")
	c.Flags().Bool("keep-tags", false, "保留已有标签并合并（默认用本次分析结果覆盖）")
	c.Flags().Bool("reanalyze", false, "重新分析已有标签的链接（默认跳过，视为 AI 已分析）")
	c.Flags().BoolP("verbose", "v", false, "逐条打印分析结果")
	return c
}

// importOptions are the import knobs resolved from flags.
type importOptions struct {
	dryRun    bool
	noLLM     bool
	keepTags  bool
	reanalyze bool
	verbose   bool
}

// importResult is what an import run produced, for the final report.
type importResult struct {
	parsed   int // valid, de-duplicated bookmarks seen
	skipped  int // invalid URLs rejected by the normalizer
	newly    int
	updated  int
	analyzed int // links the LLM described successfully
	failed   int // links the LLM could not describe (kept browser title)
	already  int // links skipped because they already carry tags
	llmOn    bool
	model    string
}

// importBookmarks normalizes each bookmark, asks the LLM for a title and
// tags one link at a time, and upserts the result with the
// import:<browser> origin.
//
// Links that already carry tags are considered already analysed and are
// left untouched (no request, no write), so re-importing a profile only
// pays for what is new; --reanalyze forces a fresh analysis instead. The
// upsert never inflates seen_count (importing is not a visit) and keeps
// "manual" entries untouched, so importing is idempotent.
func importBookmarks(cmd *cobra.Command, cfg *config.Config, browser string, bs []bookmark.Bookmark, opts importOptions) (importResult, error) {
	res := importResult{llmOn: llm.Enabled(cfg.LLMAPIKey, opts.noLLM), model: cfg.LLMModel}

	type item struct {
		e     extract.Extracted
		title string
	}
	items := make([]item, 0, len(bs))
	seen := make(map[string]bool, len(bs))
	for _, b := range bs {
		e, nerr := extract.Normalize(b.URL)
		if nerr != nil {
			res.skipped++
			continue
		}
		if seen[e.URL] {
			// The same URL can sit in several folders; analyse it once.
			continue
		}
		seen[e.URL] = true
		items = append(items, item{e: e, title: strings.TrimSpace(b.Title)})
	}
	res.parsed = len(items)
	if opts.dryRun {
		return res, nil
	}

	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return res, err
	}
	defer st.Close()

	var client *llm.Client
	if res.llmOn {
		client = llm.New(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel, cfg.LLMTimeout)
		if shown, _ := st.GetMeta("llm_notice_shown"); shown == "" {
			fmt.Fprintf(cmd.ErrOrStderr(),
				"LLM 已启用：书签将逐条发送到 %s 用于生成标题与标签；如需完全离线，请使用 --no-llm\n",
				cfg.LLMBaseURL)
			_ = st.SetMeta("llm_notice_shown", "1")
		}
	}

	// Links an LLM already described are skipped so a repeated import is
	// cheap and never rewrites good data. Hand-made tags do not count —
	// those links still get analysed.
	var tagged map[string]bool
	if !opts.reanalyze {
		tagged, err = st.AIAnalyzedURLs()
		if err != nil {
			return res, err
		}
	}

	progress := newProgressWriter(cmd.ErrOrStderr())
	for i, it := range items {
		if tagged[it.e.URL] {
			res.already++
			if opts.verbose {
				progress.clear()
				fmt.Fprintf(cmd.OutOrStdout(), "  %d/%d %s\n", i+1, len(items), it.e.URL)
				fmt.Fprintln(cmd.OutOrStdout(), "       （AI 已分析过，跳过；--reanalyze 可强制重新分析）")
			}
			continue
		}

		title, tags, ok := it.title, []string(nil), false
		if client != nil {
			progress.update(i+1, len(items), it.e.URL)
			meta, aerr := client.AnalyzeLink(cmd.Context(), it.e.URL, it.title)
			switch {
			case aerr != nil:
				res.failed++
				fmt.Fprintf(cmd.ErrOrStderr(), "\n分析失败 %s: %v\n", it.e.URL, aerr)
			default:
				ok = true
				res.analyzed++
				if t := strings.TrimSpace(meta.Title); t != "" {
					title = t
				}
				tags = normalizeTags(meta.Tags)
			}
		}

		l := model.Link{
			URL:    it.e.URL,
			RawURL: it.e.URL,
			Scheme: it.e.Scheme,
			Host:   it.e.Host,
			Title:  title,
			Origin: "import:" + browser,
		}
		if it.e.Port != 0 {
			p := it.e.Port
			l.Port = &p
		}
		id, ins, err := st.UpsertImported(l)
		if err != nil {
			progress.clear()
			return res, err
		}
		if ins {
			res.newly++
		} else {
			res.updated++
		}
		if ok {
			if err := st.MarkAIAnalyzed(id); err != nil {
				progress.clear()
				return res, err
			}
		}
		if len(tags) > 0 {
			if opts.keepTags {
				err = st.TagAddAs(id, tags, store.TagSourceAI)
			} else {
				// Refresh what the LLM said last time, keep hand-made tags.
				err = st.ReplaceTagsAs(id, tags, store.TagSourceAI)
			}
			if err != nil {
				progress.clear()
				return res, err
			}
		}
		if opts.verbose {
			progress.clear()
			fmt.Fprintf(cmd.OutOrStdout(), "  %d/%d %s\n", i+1, len(items), it.e.URL)
			fmt.Fprintf(cmd.OutOrStdout(), "       标题: %s\n", orNone(title))
			fmt.Fprintf(cmd.OutOrStdout(), "       标签: %s\n", orNone(strings.Join(tags, ", ")))
			if client != nil && !ok {
				fmt.Fprintln(cmd.OutOrStdout(), "       （LLM 分析失败，已保留原始标题）")
			}
		}
	}
	progress.done()

	mode := "bookmark"
	if client != nil {
		mode = "bookmark+llm"
	}
	_ = st.RecordExtraction(model.Extraction{
		Source: "import:" + browser, Mode: mode, LinkCount: res.newly + res.updated,
	})
	return res, nil
}

// reportImport prints the run summary: what the LLM did (analysed,
// failed, skipped as already analysed) and the insert/update counts.
func reportImport(cmd *cobra.Command, res importResult, opts importOptions) error {
	out := cmd.OutOrStdout()
	if opts.dryRun {
		fmt.Fprintf(out, "将导入 %d 条（无效 %d 条）\n", res.parsed, res.skipped)
		if !res.llmOn {
			fmt.Fprintln(out, "LLM 未启用：正式导入时只会保留浏览器原始标题，使用 --no-llm 可显式离线导入")
		}
		return nil
	}
	// Nothing new to do: every link was already described.
	if res.llmOn && res.analyzed == 0 && res.failed == 0 && res.already > 0 {
		fmt.Fprintf(out, "无需导入：%d 条 AI 已分析过，跳过 LLM（--reanalyze 可强制重新分析）\n", res.already)
		return nil
	}
	switch {
	case !res.llmOn && opts.noLLM:
		fmt.Fprintln(out, "LLM 未启用（--no-llm），只保留浏览器原始标题")
	case !res.llmOn:
		fmt.Fprintln(out, "LLM 未启用（未配置 llm_api_key），只保留浏览器原始标题")
	case res.failed == 0 && res.already == 0:
		fmt.Fprintf(out, "LLM 分析成功（%s）：%d 条\n", res.model, res.analyzed)
	case res.failed == 0:
		fmt.Fprintf(out, "LLM 分析成功（%s）：%d 条（另有 %d 条已分析过，跳过）\n",
			res.model, res.analyzed, res.already)
	default:
		fmt.Fprintf(out, "LLM 分析完成（%s）：成功 %d 条 / 失败 %d 条（失败条目保留原始标题）",
			res.model, res.analyzed, res.failed)
		if res.already > 0 {
			fmt.Fprintf(out, "，另有 %d 条已分析过跳过", res.already)
		}
		fmt.Fprintln(out)
	}
	if opts.keepTags {
		fmt.Fprintln(out, "标签：合并保留已有标签")
	} else if res.llmOn && res.analyzed > 0 {
		fmt.Fprintln(out, "标签：按本次分析结果刷新 AI 标签（手工标签保留）")
	}
	fmt.Fprintf(out, "导入 %d 条，其中新增 %d 条 / 更新 %d 条（跳过 %d 条无效",
		res.newly+res.updated, res.newly, res.updated, res.skipped)
	if res.already > 0 {
		fmt.Fprintf(out, " / %d 条已分析", res.already)
	}
	fmt.Fprintln(out, "）")
	return nil
}

// importReadError wraps a bookmark read/parse failure. A permission error
// is almost always macOS privacy protection (the terminal lacks Full Disk
// Access), which the raw EPERM does not convey.
func importReadError(browser string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return fmt.Errorf("读取 %s 书签失败: %w\n提示：macOS 需在「系统设置 → 隐私与安全性 → 完全磁盘访问权限」中允许你的终端，"+
			"或把书签文件复制到可读位置后用 btab import %s <路径>", browser, err, browser)
	}
	return fmt.Errorf("解析 %s 书签失败: %w", browser, err)
}
