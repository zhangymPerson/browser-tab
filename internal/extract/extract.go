package extract

import (
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Extracted is one link found in pasted text.
type Extracted struct {
	URL    string `json:"url"`    // normalized URL (lowercase scheme/host, default port stripped)
	Raw    string `json:"raw"`    // original text as found in the input
	Scheme string `json:"scheme"` // lowercase scheme ("http" for bare IPs)
	Host   string `json:"host"`   // lowercase host or IP
	Port   int    `json:"port"`   // explicit non-default port; 0 = none
}

var (
	schemeRe = regexp.MustCompile(`(?i)\b(https?|ftps?|sftp|ssh|file|ws|wss)://[^\s]+`)
	ipRe     = regexp.MustCompile(`\d{1,3}(?:\.\d{1,3}){3}(?::\d{1,5})?`)

	// allowedSchemes is the FR-1 whitelist.
	allowedSchemes = map[string]bool{
		"http": true, "https": true, "ftp": true, "ftps": true,
		"sftp": true, "ssh": true, "file": true, "ws": true, "wss": true,
	}

	// defaultPorts are stripped during normalization (FR-7).
	defaultPorts = map[string]int{"http": 80, "https": 443, "ftp": 21}

	// trailing punctuation trimmed from candidates, both ASCII and
	// full-width forms (FR-1 post-processing).
	trailingPunct = "\"'<>()[]{}，。；：（）【】,.;:"
)

// Extract finds all links in text: whitelisted-scheme URLs and bare
// IPv4 / IP:port (FR-1). Input CRLF is stripped first; duplicates within
// the input are collapsed keeping the first occurrence; results are in
// input order. Bare IPs get scheme http so a browser can open them.
func Extract(text string) []Extracted {
	text = strings.ReplaceAll(text, "\r", "")

	type cand struct {
		pos int
		e   Extracted
	}
	var cands []cand

	for _, loc := range schemeRe.FindAllStringIndex(text, -1) {
		m := strings.TrimRight(text[loc[0]:loc[1]], trailingPunct)
		e, err := parseSchemeURL(m, m)
		if err != nil {
			continue
		}
		cands = append(cands, cand{loc[0], e})
	}

	for _, loc := range ipRe.FindAllStringIndex(text, -1) {
		// Reject candidates glued to longer dotted/digit runs (e.g. the
		// digits inside 999.1.1.1 or a trailing .6 on 10.0.0.5.6).
		if loc[0] > 0 && isDigitDot(text[loc[0]-1]) {
			continue
		}
		if loc[1] < len(text) && isDigitDot(text[loc[1]]) {
			continue
		}
		m := text[loc[0]:loc[1]]
		e, err := parseIP(m, m)
		if err != nil {
			continue
		}
		cands = append(cands, cand{loc[0], e})
	}

	sort.SliceStable(cands, func(i, j int) bool { return cands[i].pos < cands[j].pos })

	seen := map[string]bool{}
	var out []Extracted
	for _, c := range cands {
		if seen[c.e.URL] {
			continue
		}
		seen[c.e.URL] = true
		out = append(out, c.e)
	}
	return out
}

// Normalize returns the first link found in raw, for single-item use by
// tests and the future LLM result ingestion.
func Normalize(raw string) (Extracted, error) {
	extracted := Extract(raw)
	if len(extracted) == 0 {
		return Extracted{}, fmt.Errorf("no link found in %q", raw)
	}
	return extracted[0], nil
}

// NormalizeLoose is the LLM-path sibling of Normalize: it additionally
// accepts scheme-less domains such as example.com/path, defaulting them
// to https:// so a browser can open them. The plain regex path must NOT
// use this (scheme-less domains are LLM-only per FR-1); callers that do
// use it must first run Extract/Normalize.
func NormalizeLoose(raw string) (Extracted, error) {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimRight(raw, trailingPunct)
	if raw == "" {
		return Extracted{}, fmt.Errorf("empty input")
	}
	e, err := Normalize(raw)
	if err == nil {
		return e, nil
	}
	// Scheme-less: prepend https:// and re-parse. url.Parse rejects
	// strings containing spaces (e.g. "1.5 版本"), so non-domains fail.
	e, err = parseSchemeURL("https://"+raw, raw)
	if err != nil {
		return Extracted{}, err
	}
	if e.Host == "" {
		return Extracted{}, fmt.Errorf("no host in %q", raw)
	}
	return e, nil
}

func isDigitDot(b byte) bool {
	return (b >= '0' && b <= '9') || b == '.'
}

func parseSchemeURL(raw, orig string) (Extracted, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return Extracted{}, err
	}
	scheme := strings.ToLower(u.Scheme)
	if !allowedSchemes[scheme] {
		return Extracted{}, fmt.Errorf("scheme %q not allowed", scheme)
	}
	host := strings.ToLower(u.Hostname())

	port := u.Port()
	portInt := 0
	if port != "" {
		p, err := strconv.Atoi(port)
		if err != nil {
			return Extracted{}, err
		}
		if defaultPorts[scheme] == p {
			port = ""
		} else {
			portInt = p
		}
	}
	hp := host
	if port != "" {
		hp = host + ":" + port
	}

	path := u.EscapedPath()
	if strings.HasSuffix(path, "/") {
		if path == "/" && u.RawQuery == "" && u.Fragment == "" {
			path = ""
		} else {
			path = strings.TrimSuffix(path, "/")
		}
	}
	q := ""
	if u.RawQuery != "" {
		q = "?" + u.RawQuery
	}
	f := ""
	if u.Fragment != "" {
		f = "#" + u.Fragment
	}
	return Extracted{
		URL:    scheme + "://" + hp + path + q + f,
		Raw:    orig,
		Scheme: scheme,
		Host:   host,
		Port:   portInt,
	}, nil
}

func parseIP(match, orig string) (Extracted, error) {
	host := match
	port := ""
	if i := strings.LastIndex(match, ":"); i >= 0 {
		host = match[:i]
		port = match[i+1:]
	}
	octets := strings.Split(host, ".")
	if len(octets) != 4 {
		return Extracted{}, fmt.Errorf("not an IPv4: %q", match)
	}
	for _, o := range octets {
		n, err := strconv.Atoi(o)
		if err != nil || n < 0 || n > 255 {
			return Extracted{}, fmt.Errorf("octet %q out of range", o)
		}
	}
	portInt := 0
	if port != "" {
		p, err := strconv.Atoi(port)
		if err != nil || p < 1 || p > 65535 {
			return Extracted{}, fmt.Errorf("port %q out of range", port)
		}
		portInt = p
	}
	u := "http://" + host
	if port != "" {
		u += ":" + port
	}
	return Extracted{URL: u, Raw: orig, Scheme: "http", Host: host, Port: portInt}, nil
}
