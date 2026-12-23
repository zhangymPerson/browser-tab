// Package bookmark parses browser bookmark files (Chrome/Edge JSON,
// Firefox places.sqlite, Safari Bookmarks.plist) into a flat list, and
// detects the default bookmark file paths per platform. Parsers are pure
// functions; the CLI layer decides whether to write anything.
package bookmark

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

func firstExisting(p string) string {
	if p == "" {
		return ""
	}
	if _, err := os.Stat(p); err == nil {
		return p
	}
	return ""
}

// DetectChromePath returns the default Chrome Bookmarks file path, or ""
// when no profile is present.
func DetectChromePath() string {
	return firstExisting(chromiumBookmarks("google-chrome", "Google/Chrome"))
}

// DetectEdgePath returns the default Edge Bookmarks file path, or "".
func DetectEdgePath() string {
	return firstExisting(chromiumBookmarks("microsoft-edge", "Microsoft/Edge"))
}

// chromiumBookmarks builds the per-OS Bookmarks path for a Chromium
// browser given its Unix profile dir and its mac/Windows data dir.
func chromiumBookmarks(unixDir, brandedDir string) string {
	switch runtime.GOOS {
	case "darwin":
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Library", "Application Support", brandedDir, "Default", "Bookmarks")
	case "windows":
		base := os.Getenv("LOCALAPPDATA")
		if base == "" {
			return ""
		}
		return filepath.Join(base, brandedDir, "User Data", "Default", "Bookmarks")
	default:
		base := os.Getenv("XDG_CONFIG_HOME")
		if base == "" {
			home, _ := os.UserHomeDir()
			base = filepath.Join(home, ".config")
		}
		return filepath.Join(base, unixDir, "Default", "Bookmarks")
	}
}
