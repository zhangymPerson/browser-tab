package model

// Link is one stored URL. Field names and json tags are the stable wire
// format for --json output; do not rename without a schema version bump.
type Link struct {
	ID             int64  `json:"id"`
	URL            string `json:"url"`
	RawURL         string `json:"raw_url"`
	Scheme         string `json:"scheme"`
	Host           string `json:"host"`
	Port           *int   `json:"port"`
	Title          string `json:"title"`
	Note           string `json:"note"`
	Freq           int64  `json:"freq"`
	SeenCount      int64  `json:"seen_count"`
	Origin         string `json:"origin"`
	FirstSeenAt    string `json:"first_seen_at"`
	LastSeenAt     string `json:"last_seen_at"`
	LastAccessedAt string `json:"last_accessed_at"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

// LinkWithTags is a link with its tag names attached (for display).
type LinkWithTags struct {
	Link
	Tags []string `json:"tags"`
}

// Stats is the `btab stats` result.
type Stats struct {
	Links       int    `json:"links"`
	Tags        int    `json:"tags"`
	Extractions int    `json:"extractions"`
	Top         []Link `json:"top"`
}

// LLMLink is one link returned by the LLM extraction mode.
type LLMLink struct {
	URL   string   `json:"url"`
	Title string   `json:"title"`
	Tags  []string `json:"tags"`
	Note  string   `json:"note"`
}

// LLMResponse is the tolerated JSON shape the model returns: a links
// array. ParseJSON in internal/llm also accepts a bare array of links.
type LLMResponse struct {
	Links []LLMLink `json:"links"`
}

// Extraction is one audit record of an add/extract run.
type Extraction struct {
	Source    string `json:"source"`
	Mode      string `json:"mode"`
	InputLen  int    `json:"input_len"`
	LinkCount int    `json:"link_count"`
}
