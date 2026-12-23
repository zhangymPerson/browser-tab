package cli

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportJSON(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "--tag", "ops,dev", "https://example.com"); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "links.json")
	stdout, _, err := runCmdIO(t, "", "export", "--db", db, out)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if !strings.Contains(stdout, "已导出 1 条到") {
		t.Fatalf("summary should mention 已导出 1 条, got: %q", stdout)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\"url\": \"https://example.com\"") {
		t.Fatalf("json should contain the link, got: %s", data)
	}
	if !strings.Contains(string(data), "\"dev\"") || !strings.Contains(string(data), "\"ops\"") {
		t.Fatalf("json should contain tags, got: %s", data)
	}
}

func TestExportRefusesOverwrite(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "links.json")
	if err := os.WriteFile(out, []byte("keep me"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, _, err := runCmdIO(t, "", "export", "--db", db, out)
	if err == nil {
		t.Fatal("export must refuse to overwrite existing file")
	}
	if !strings.Contains(err.Error(), "使用 --force 覆盖") {
		t.Errorf("error should mention --force, got: %q", err.Error())
	}
	data, _ := os.ReadFile(out)
	if string(data) != "keep me" {
		t.Errorf("existing file was modified: %q", data)
	}
}

func TestExportForceOverwrites(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "https://example.com"); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "links.json")
	if err := os.WriteFile(out, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := runCmdIO(t, "", "export", "--db", db, "--force", out)
	if err != nil {
		t.Fatalf("export --force: %v", err)
	}
	if !strings.Contains(stdout, "已导出 1 条到") {
		t.Fatalf("summary missing, got: %q", stdout)
	}
}

func TestExportCSVRoundTrip(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	// title with comma, quotes and newline to exercise CSV escaping
	if _, _, err := runCmdIO(t, "", "add", "--db", db, "--title", "a,b \"say\" \nhi", "https://csv.com"); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "links.csv")
	stdout, _, err := runCmdIO(t, "", "export", "--db", db, "--format", "csv", out)
	if err != nil {
		t.Fatalf("export csv: %v", err)
	}
	if !strings.Contains(stdout, "已导出 1 条到") {
		t.Fatalf("summary missing, got: %q", stdout)
	}
	f, err := os.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatalf("csv readback: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want header + 1", len(rows))
	}
	header := "id,url,raw_url,scheme,host,port,title,note,freq,seen_count,origin,first_seen_at,last_seen_at,last_accessed_at,created_at,updated_at,tags"
	if got := strings.Join(rows[0], ","); got != header {
		t.Fatalf("header:\n got %q\nwant %q", got, header)
	}
	found := false
	for _, r := range rows[1:] {
		if r[1] == "https://csv.com" {
			found = true
			if r[6] != "a,b \"say\" \nhi" {
				t.Errorf("title lost on round-trip: %q", r[6])
			}
		}
	}
	if !found {
		t.Fatal("csv did not contain https://csv.com row")
	}
}

func TestExportBadFormat(t *testing.T) {
	clearBTABEnv(t)
	db := filepath.Join(t.TempDir(), "btab.db")
	_, _, err := runCmdIO(t, "", "export", "--db", db, "--format", "xml", "x.json")
	if err == nil {
		t.Fatal("invalid --format must error")
	}
	if !strings.Contains(err.Error(), "json/csv") {
		t.Errorf("error should mention supported formats, got: %q", err.Error())
	}
}
