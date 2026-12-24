package cli

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"

	"browser-tab/internal/model"
	"browser-tab/internal/store"
	"browser-tab/internal/tui"

	"github.com/spf13/cobra"
)

// openURL launches the platform default browser for a URL. It is a
// variable so tests can stub it without spawning a real browser.
var openURL = openInBrowser

func openInBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func openCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "open [id|关键字...]",
		Short: "打开链接（浏览器）并累计使用频次",
		Long:  "打开链接（浏览器）并累计使用频次。\n\n不带参数时在终端中交互选择；给 id 直接打开；给关键字时按模糊匹配\n取最相关的一条，多个关键字用空格分隔表示“同时包含”（如 btab open a b）。",
		// Space-separated terms are a single AND query (fzf style), so
		// accept any number of args and join them.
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

			var lw model.LinkWithTags
			query := strings.Join(args, " ")
			if len(args) == 0 {
				// No id/query: on a TTY, fuzzy-pick one link to open.
				if !tui.IsInteractive() {
					return errors.New("open 需要 <id|关键字>；在终端中可直接交互选择")
				}
				all, err := st.List("freq", "")
				if err != nil {
					return err
				}
				lw, err = tui.PickLinks(all)
				if err != nil {
					return err
				}
				return openLink(cmd, st, lw)
			}

			// A single numeric arg is a link id.
			if len(args) == 1 {
				if id, err := strconv.ParseInt(args[0], 10, 64); err == nil {
					lw, err = st.Get(id)
					if err != nil {
						return err
					}
					return openLink(cmd, st, lw)
				}
			}

			all, err := st.List("freq", "")
			if err != nil {
				return err
			}
			return openBestMatch(cmd, st, query, all)
		},
	}
}

// openBestMatch opens the top-ranked link for a (possibly multi-term)
// query.
func openBestMatch(cmd *cobra.Command, st *store.Store, query string, all []model.LinkWithTags) error {
	ranked := tui.RankLinks(query, all)
	if len(ranked) == 0 {
		return fmt.Errorf("未找到匹配的链接: %q", query)
	}
	return openLink(cmd, st, ranked[0].Link)
}

// openLink bumps the link's use count and hands it to the browser.
func openLink(cmd *cobra.Command, st *store.Store, lw model.LinkWithTags) error {
	if err := st.Open(lw.ID); err != nil {
		return err
	}
	if err := openURL(lw.URL); err != nil {
		return fmt.Errorf("打开浏览器失败: %w", err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "已打开: %s (freq=%d)\n", lw.URL, lw.Freq+1)
	return nil
}
