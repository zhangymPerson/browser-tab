// Package bookmark parses browser bookmark files (Chrome/Edge JSON,
// Firefox places.sqlite, Safari Bookmarks.plist) into a flat list, and
// detects the default bookmark file paths per platform. Parsers are pure
// functions; the CLI layer decides whether to write anything.
package bookmark

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"howett.net/plist"
	_ "modernc.org/sqlite"
)

// Bookmark is one imported browser bookmark.
type Bookmark struct {
	URL   string
	Title string
}

// --- Chrome / Edge (same Bookmarks JSON shape) ---

type chromeRoot struct {
	Roots struct {
		BookmarkBar chromeNode `json:"bookmark_bar"`
		Other       chromeNode `json:"other"`
		Synced      chromeNode `json:"synced"`
	} `json:"roots"`
}

type chromeNode struct {
	Type     string       `json:"type"`
	Name     string       `json:"name"`
	URL      string       `json:"url"`
	Children []chromeNode `json:"children"`
}

// ParseChrome reads a Chrome/Edge Bookmarks JSON. It walks bookmark_bar,
// other and synced roots depth-first, collecting type=="url" nodes in
// order; type=="folder" nodes are recursed. Duplicate URLs within one
// file keep only the first occurrence.
func ParseChrome(data []byte) ([]Bookmark, error) {
	var root chromeRoot
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse chrome bookmarks: %w", err)
	}
	seen := map[string]bool{}
	var out []Bookmark
	var walk func(node chromeNode)
	walk = func(node chromeNode) {
		switch node.Type {
		case "url":
			if seen[node.URL] {
				return
			}
			seen[node.URL] = true
			out = append(out, Bookmark{URL: node.URL, Title: node.Name})
		case "folder", "": // empty type = container node (roots have none)
			for _, c := range node.Children {
				walk(c)
			}
		}
	}
	walk(root.Roots.BookmarkBar)
	walk(root.Roots.Other)
	walk(root.Roots.Synced)
	return out, nil
}

// --- default path detection ---

func firstExisting(paths ...string) string {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// chromiumBrowser identifies one Chromium-family browser's on-disk
// locations. The macOS data dir and the Windows vendor dir are NOT the
// same string: Edge ships as "Microsoft Edge" on macOS but
// "Microsoft\Edge" (nested vendor/product) on Windows. Conflating them is
// why `btab import edge` used to report a missing bookmarks file on macOS.
type chromiumBrowser struct {
	macDir  string // ~/Library/Application Support/<macDir>
	winDir  string // %LOCALAPPDATA%\<winDir>\User Data
	unixDir string // $XDG_CONFIG_HOME/<unixDir>
}

var (
	chromeBrowser = chromiumBrowser{
		macDir:  "Google/Chrome",
		winDir:  "Google/Chrome",
		unixDir: "google-chrome",
	}
	edgeBrowser = chromiumBrowser{
		macDir:  "Microsoft Edge",
		winDir:  "Microsoft/Edge",
		unixDir: "microsoft-edge",
	}
)

// DetectChromePath returns the default Chrome Bookmarks file path, or ""
// when no profile is present.
func DetectChromePath() string {
	return chromiumBookmarks(chromeBrowser)
}

// DetectEdgePath returns the default Edge Bookmarks file path, or "".
func DetectEdgePath() string {
	return chromiumBookmarks(edgeBrowser)
}

// chromiumDataDir is the directory that holds one folder per Chromium
// profile, or "" when the OS location cannot be resolved.
func chromiumDataDir(b chromiumBrowser) string {
	switch runtime.GOOS {
	case "darwin":
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		return filepath.Join(home, "Library", "Application Support", b.macDir)
	case "windows":
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			return ""
		}
		return filepath.Join(base, b.winDir, "User Data")
	default:
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return ""
			}
			base = filepath.Join(home, ".config")
		}
		return filepath.Join(base, b.unixDir)
	}
}

// chromiumBookmarks finds the Bookmarks file for a Chromium browser: the
// Default profile first, then Profile 1..N (multi-profile installs keep
// bookmarks in whichever profile is active).
func chromiumBookmarks(b chromiumBrowser) string {
	return firstExisting(chromiumCandidates(b)...)
}

// chromiumCandidates lists the Bookmarks paths to try, in priority order.
// The first entry is returned by ChromiumDefaultPath even when nothing
// exists, so error messages can show where we looked.
func chromiumCandidates(b chromiumBrowser) []string {
	dir := chromiumDataDir(b)
	if dir == "" {
		return nil
	}
	paths := []string{filepath.Join(dir, "Default", "Bookmarks")}
	matches, err := filepath.Glob(filepath.Join(dir, "Profile *", "Bookmarks"))
	if err == nil {
		sort.Strings(matches)
		paths = append(paths, matches...)
	}
	return paths
}

// ChromiumDefaultPath is the primary bookmarks location for a browser
// name ("chrome"/"edge"), whether or not it exists.
func ChromiumDefaultPath(browser string) string {
	var b chromiumBrowser
	switch browser {
	case "chrome":
		b = chromeBrowser
	case "edge":
		b = edgeBrowser
	default:
		return ""
	}
	if paths := chromiumCandidates(b); len(paths) > 0 {
		return paths[0]
	}
	return ""
}

// --- Firefox (places.sqlite) ---

// ParseFirefox reads bookmarks from a Firefox places.sqlite (read-only).
// Bookmarked places are moz_bookmarks rows of type 1 whose fk points at
// moz_places; folders (type 2) and tags (type 3) are ignored.
func ParseFirefox(dbPath string) ([]Bookmark, error) {
	db, err := sql.Open("sqlite", "file:"+dbPath+"?mode=ro&immutable=1")
	if err != nil {
		return nil, fmt.Errorf("open firefox places.sqlite: %w", err)
	}
	defer db.Close()
	rows, err := db.Query(`SELECT p.url, COALESCE(b.title, '') FROM moz_bookmarks b
		JOIN moz_places p ON p.id = b.fk
		WHERE b.type = 1 AND b.fk IS NOT NULL`)
	if err != nil {
		return nil, fmt.Errorf("query firefox bookmarks: %w", err)
	}
	defer rows.Close()
	var out []Bookmark
	for rows.Next() {
		var b Bookmark
		if err := rows.Scan(&b.URL, &b.Title); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// firefoxProfileDir returns the Firefox profiles directory for this OS.
func firefoxProfileDir() string {
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Library", "Application Support", "Firefox")
	case "windows":
		base := os.Getenv("APPDATA")
		if base == "" {
			return ""
		}
		return filepath.Join(base, "Mozilla", "Firefox")
	default:
		home, _ := os.UserHomeDir()
		m := filepath.Join(home, ".mozilla", "firefox")
		if existing(m) {
			return m
		}
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			xdg = filepath.Join(home, ".config")
		}
		return filepath.Join(xdg, "firefox")
	}
}

func existing(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// DetectFirefoxPath finds the default profile's places.sqlite via
// profiles.ini (preferring the Default=1 profile), or "".
func DetectFirefoxPath() string {
	dir := firefoxProfileDir()
	if dir == "" {
		return ""
	}
	ini := filepath.Join(dir, "profiles.ini")
	data, err := os.ReadFile(ini)
	if err != nil {
		return ""
	}
	type profile struct {
		path       string
		isRelative bool
		isDefault  bool
	}
	var (
		profiles []profile
		defaults []profile
		current  *profile
	)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.Trim(line, "[]")
			if strings.HasPrefix(sec, "Profile") {
				profiles = append(profiles, profile{})
				current = &profiles[len(profiles)-1]
			} else {
				current = nil
			}
			continue
		}
		if current == nil {
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok {
			switch strings.TrimSpace(k) {
			case "Path":
				current.path = strings.TrimSpace(v)
			case "IsRelative":
				current.isRelative = strings.TrimSpace(v) == "1"
			case "Default":
				current.isDefault = strings.TrimSpace(v) == "1"
			}
		}
	}
	for _, p := range profiles {
		if p.isDefault {
			defaults = append(defaults, p)
		}
	}
	candidates := defaults
	if len(candidates) == 0 {
		candidates = profiles
	}
	for _, p := range candidates {
		if p.path == "" {
			continue
		}
		full := p.path
		if p.isRelative {
			full = filepath.Join(dir, p.path)
		}
		if existing(filepath.Join(full, "places.sqlite")) {
			return filepath.Join(full, "places.sqlite")
		}
	}
	return ""
}

// --- Safari (Bookmarks.plist) ---

type safariNode struct {
	WebBookmarkType string       `plist:"WebBookmarkType"`
	URLString       string       `plist:"URLString"`
	Title           string       `plist:"Title"`
	Children        []safariNode `plist:"Children"`
}

// ParseSafari reads Safari Bookmarks.plist (XML or binary plist). Leaves
// without a URLString are dropped; folders are recursed.
func ParseSafari(data []byte) ([]Bookmark, error) {
	var root struct {
		Children []safariNode `plist:"Children"`
	}
	if _, err := plist.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse safari bookmarks: %w", err)
	}
	var out []Bookmark
	var walk func(nodes []safariNode)
	walk = func(nodes []safariNode) {
		for _, n := range nodes {
			switch n.WebBookmarkType {
			case "WebBookmarkTypeLeaf":
				if n.URLString == "" {
					continue
				}
				out = append(out, Bookmark{URL: n.URLString, Title: n.Title})
			case "WebBookmarkTypeList":
				walk(n.Children)
			}
		}
	}
	walk(root.Children)
	return out, nil
}

// safariBookmarksPath is where Safari keeps its bookmarks on macOS.
func safariBookmarksPath() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, "Library", "Safari", "Bookmarks.plist")
}

// DetectSafariPath returns the default Safari Bookmarks.plist, or ""
// (Safari only ships on macOS).
func DetectSafariPath() string {
	return firstExisting(safariBookmarksPath())
}

// DefaultPath is the conventional bookmarks location for a browser name,
// whether or not it exists ("" when it cannot be determined). It lets
// errors say where detection looked instead of just "not found".
func DefaultPath(browser string) string {
	switch browser {
	case "chrome", "edge":
		return ChromiumDefaultPath(browser)
	case "safari":
		return safariBookmarksPath()
	}
	return ""
}
