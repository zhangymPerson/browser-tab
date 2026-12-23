package cli

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"browser-tab/internal/model"
	"browser-tab/internal/store"

	"github.com/spf13/cobra"
)

// exportColumns is the fixed CSV header (id … updated_at plus tags,
// joined with ';').
var exportColumns = []string{
	"id", "url", "raw_url", "scheme", "host", "port", "title", "note",
	"freq", "seen_count", "origin", "first_seen_at", "last_seen_at",
	"last_accessed_at", "created_at", "updated_at", "tags",
}

func exportCmd() *cobra.Command {
	c := &cobra.Command{
		Use:   "export <输出文件> [--format json|csv] [--force]",
		Short: "导出全部链接为 JSON 或 CSV",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig(cmd)
			if err != nil {
				return err
			}
			format, _ := cmd.Flags().GetString("format")
			if format != "json" && format != "csv" {
				return fmt.Errorf("未知格式 %q（支持 json/csv）", format)
			}
			force, _ := cmd.Flags().GetBool("force")
			out := args[0]
			if !force {
				if _, err := os.Stat(out); err == nil {
					return fmt.Errorf("文件已存在，使用 --force 覆盖: %s", out)
				}
			}

			st, err := store.Open(cfg.DBPath)
			if err != nil {
				return err
			}
			defer st.Close()
			links, err := st.List("", "")
			if err != nil {
				return err
			}

			switch format {
			case "json":
				b, err := json.MarshalIndent(links, "", "  ")
				if err != nil {
					return err
				}
				b = append(b, '\n')
				if err := os.WriteFile(out, b, 0o644); err != nil {
					return err
				}
			case "csv":
				if err := writeCSV(out, links); err != nil {
					return err
				}
			}
			fmt.Fprintf(cmd.OutOrStdout(), "已导出 %d 条到 %s\n", len(links), out)
			return nil
		},
	}
	c.Flags().String("format", "json", "输出格式：json 或 csv")
	c.Flags().Bool("force", false, "覆盖已存在的输出文件")
	return c
}

// writeCSV writes links as escaped CSV with a fixed header.
func writeCSV(path string, links []model.LinkWithTags) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	if err := w.Write(exportColumns); err != nil {
		return err
	}
	for _, l := range links {
		port := ""
		if l.Port != nil {
			port = strconv.Itoa(*l.Port)
		}
		row := []string{
			strconv.FormatInt(l.ID, 10),
			l.URL,
			l.RawURL,
			l.Scheme,
			l.Host,
			port,
			l.Title,
			l.Note,
			strconv.FormatInt(l.Freq, 10),
			strconv.FormatInt(l.SeenCount, 10),
			l.Origin,
			l.FirstSeenAt,
			l.LastSeenAt,
			l.LastAccessedAt,
			l.CreatedAt,
			l.UpdatedAt,
			strings.Join(l.Tags, ";"),
		}
		if err := w.Write(row); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
