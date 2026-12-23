package cli

import (
	"fmt"
	"os"

	"browser-tab/internal/bookmark"
	"browser-tab/internal/extract"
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
		Short: "导入浏览器书签（自动探测默认位置或指定路径）",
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
					return fmt.Errorf("未找到 %s 的书签文件，请显式指定路径", browser)
				}
			}
			bs, err := parse(path)
			if err != nil {
				return fmt.Errorf("解析 %s 书签失败: %w", browser, err)
			}

			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			dryRun, _ := cmd.Flags().GetBool("dry-run")
			newly, updated, skipped, err := importBookmarks(cmd, cfg.DBPath, browser, bs, dryRun)
			if err != nil {
				return err
			}
			if dryRun {
				fmt.Fprintf(cmd.OutOrStdout(), "将导入 %d 条（无效 %d 条）\n", newly, skipped)
				return nil
			}
			fmt.Fprintf(cmd.OutOrStdout(), "导入 %d 条，其中新增 %d 条 / 更新 %d 条（跳过 %d 条无效）\n",
				newly+updated, newly, updated, skipped)
			return nil
		},
	}
	c.Flags().Bool("dry-run", false, "只预览将导入的数量，不写入数据库")
	return c
}

// importBookmarks normalizes each bookmark and upserts it with the
// import:<browser> origin, sharing the dedup semantics of `btab add`.
// On dry-run it only counts valid/invalid bookmarks and never touches
// the database.
func importBookmarks(cmd *cobra.Command, dbPath, browser string, bs []bookmark.Bookmark, dryRun bool) (newly, updated, skipped int, err error) {
	type item struct {
		b bookmark.Bookmark
		e extract.Extracted
	}
	var items []item
	for _, b := range bs {
		e, nerr := extract.Normalize(b.URL)
		if nerr != nil {
			skipped++
			continue
		}
		items = append(items, item{b, e})
	}
	if dryRun {
		return len(items), 0, skipped, nil
	}

	st, err := store.Open(dbPath)
	if err != nil {
		return 0, 0, skipped, err
	}
	defer st.Close()

	for _, it := range items {
		l := model.Link{
			URL:    it.e.URL,
			RawURL: it.b.URL,
			Scheme: it.e.Scheme,
			Host:   it.e.Host,
			Title:  it.b.Title,
			Origin: "import:" + browser,
		}
		if it.e.Port != 0 {
			p := it.e.Port
			l.Port = &p
		}
		_, ins, err := st.UpsertLink(l)
		if err != nil {
			return newly, updated, skipped, err
		}
		if ins {
			newly++
		} else {
			updated++
		}
	}
	_ = st.RecordExtraction(model.Extraction{
		Source: "import:" + browser, Mode: "bookmark", LinkCount: newly + updated,
	})
	return newly, updated, skipped, nil
}
