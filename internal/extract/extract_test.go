package extract

import (
	"reflect"
	"testing"
)

func TestExtract(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"scheme http", "https://example.com/a", []string{"https://example.com/a"}},
		{"ftp", "ftp://files.host/share", []string{"ftp://files.host/share"}},
		{"bare ip", "10.0.0.5", []string{"http://10.0.0.5"}},
		{"ip port", "10.0.0.5:8080", []string{"http://10.0.0.5:8080"}},
		{"trailing punct and query", "https://example.com/a, 和 https://b.com?x=1&y=2",
			[]string{"https://example.com/a", "https://b.com?x=1&y=2"}},
		{"quoted url", `"https://example.com/a"`, []string{"https://example.com/a"}},
		{"no scheme domain and decimals", "看下 1.5 的版本，example.com/path 不在正则范围", nil},
		{"invalid ip and port", "999.1.1.1 和 10.0.0.5:99999 都非法", nil},
		{"crlf input", "行1\r\nhttps://example.com 行2", []string{"https://example.com"}},
		{"dedup in input", "https://a.com https://a.com https://b.com",
			[]string{"https://a.com", "https://b.com"}},
		{"default port stripped", "https://example.com:443/a", []string{"https://example.com/a"}},
		{"trailing slash stripped", "https://example.com/", []string{"https://example.com"}},
		{"uppercase scheme and host", "HTTPS://Example.com/A", []string{"https://example.com/A"}},
		{"unknown scheme ignored", "gopher://x.com", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Extract(tc.in)
			var urls []string
			for _, e := range got {
				urls = append(urls, e.URL)
			}
			if !reflect.DeepEqual(urls, tc.want) {
				t.Errorf("Extract(%q) = %v, want %v", tc.in, urls, tc.want)
			}
		})
	}
}

func TestNormalizeLoose(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string // normalized URL, or "" when an error is expected
	}{
		{"scheme url", "http://Example.COM:80/x/", "http://example.com/x"},
		{"bare ip", "10.0.0.5", "http://10.0.0.5"},
		{"bare ip port", "10.0.0.5:8080", "http://10.0.0.5:8080"},
		{"bare domain", "example.com/path", "https://example.com/path"},
		{"bare domain www", "www.example.com", "https://www.example.com"},
		{"domain keeps query and fragment", "example.com/p?q=1#f", "https://example.com/p?q=1#f"},
		{"fenced punct", "（https://a.com，）", "https://a.com"},
		{"not a domain", "1.5 版本", ""},
		{"not a domain words", "hello world", ""},
		{"empty", "", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, err := NormalizeLoose(c.in)
			if c.want == "" {
				if err == nil {
					t.Fatalf("NormalizeLoose(%q) expected error, got %+v", c.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeLoose(%q): %v", c.in, err)
			}
			if got.URL != c.want {
				t.Errorf("NormalizeLoose(%q).URL = %q, want %q", c.in, got.URL, c.want)
			}
		})
	}
}

func TestNormalizeLooseNotPickedByExtract(t *testing.T) {
	// Scheme-less domains stay out of the plain regex path: Extract must
	// not find example.com/path, only NormalizeLoose (LLM path) may.
	in := "example.com/path"
	if got := Extract(in); len(got) != 0 {
		t.Fatalf("Extract(%q) = %+v, want no match", in, got)
	}
	if _, err := NormalizeLoose(in); err != nil {
		t.Fatalf("NormalizeLoose(%q): %v", in, err)
	}
}

func TestNormalize(t *testing.T) {
	got, err := Normalize("HTTPS://Example.com/")
	if err != nil {
		t.Fatal(err)
	}
	if got.URL != "https://example.com" || got.Scheme != "https" || got.Host != "example.com" || got.Port != 0 {
		t.Errorf("Normalize(%q) = %+v", "HTTPS://Example.com/", got)
	}

	ip, err := Normalize("10.0.0.5:8080")
	if err != nil {
		t.Fatal(err)
	}
	if ip.URL != "http://10.0.0.5:8080" || ip.Scheme != "http" || ip.Host != "10.0.0.5" || ip.Port != 8080 {
		t.Errorf("Normalize(ip:port) = %+v", ip)
	}

	if _, err := Normalize("没有任何链接"); err == nil {
		t.Error("Normalize should error when no link is present")
	}
}
