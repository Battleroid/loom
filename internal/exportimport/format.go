package exportimport

import (
	"encoding/json"
	"regexp"
)

// Format is the export format version this server writes and reads
// (docs/export-format.md).
const Format = 1

// FileName is the download's base name.
const FileName = "loom-export-v1.zip"

// Entry names (docs/export-format.md, "Layout").
const (
	manifestName = "manifest.json"
	mediaJSON    = "media.json"
	unfurlsJSON  = "unfurls.json"
)

// Manifest is manifest.json.
type Manifest struct {
	Format     int          `json:"format"`
	ExportedAt int64        `json:"exportedAt"`
	Source     Source       `json:"source"`
	Project    ProjectMeta  `json:"project"`
	Boards     []BoardMeta  `json:"boards"`
	Users      []UserMeta   `json:"users"`
	Members    *MembersMeta `json:"members,omitempty"`
	Links      []LinkMeta   `json:"links,omitempty"`
	Files      []FileEntry  `json:"files"`
}

// Source says where the export came from.
type Source struct {
	Version string `json:"version"`
	Host    string `json:"host"`
}

// ProjectMeta is the exported project.
type ProjectMeta struct {
	Name    string `json:"name"`
	Slug    string `json:"slug"`
	Created int64  `json:"created"`
}

// BoardMeta is one exported board.
type BoardMeta struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Slug     string          `json:"slug"`
	Settings json.RawMessage `json:"settings"`
	Created  int64           `json:"created"`
}

// UserMeta is an author referenced by a node or an edge.
type UserMeta struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
}

// MembersMeta lists the project's and boards' members (?include=permissions).
type MembersMeta struct {
	Project []MemberMeta `json:"project"`
	Boards  []MemberMeta `json:"boards"`
}

// MemberMeta is one member. Board is set for board members.
type MemberMeta struct {
	Board       string `json:"board,omitempty"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Email       string `json:"email"`
	Role        string `json:"role"`
}

// LinkMeta describes a live share link, for information only: its token
// is not exportable (only a hash is stored) and import never re-creates it.
type LinkMeta struct {
	Board    string `json:"board"`
	Kind     string `json:"kind"`
	Label    string `json:"label"`
	Created  int64  `json:"created"`
	Expires  *int64 `json:"expires"`
	LastUsed *int64 `json:"lastUsed"`
	Uses     int64  `json:"uses"`
}

// FileEntry is one archive entry other than manifest.json.
type FileEntry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

// MediaMeta is one media.json entry.
type MediaMeta struct {
	ID     string `json:"id"`
	Board  string `json:"board"`
	Kind   string `json:"kind"`
	Mime   string `json:"mime"`
	Size   int64  `json:"size"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
}

// UnfurlMeta is one unfurls.json entry: the stored preview (UnfurlJSON in
// JSON) and its re-hosted assets.
type UnfurlMeta struct {
	ID        string          `json:"id"`
	URL       string          `json:"url"`
	Provider  string          `json:"provider"`
	Status    string          `json:"status"`
	JSON      json.RawMessage `json:"json"`
	FetchedAt int64           `json:"fetchedAt"`
	ExpiresAt int64           `json:"expiresAt"`
	Assets    []AssetMeta     `json:"assets"`
}

// AssetMeta is one re-hosted unfurl file.
type AssetMeta struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Mime   string `json:"mime"`
	Size   int64  `json:"size"`
	W      int    `json:"w"`
	H      int    `json:"h"`
	SHA256 string `json:"sha256"`
	Source string `json:"source"`
}

// Limits on what an import may contain. Sizes are bytes actually read.
const (
	maxEntries      = 50_000
	maxBoards       = 1_000
	maxMetaJSON     = 16 << 20  // manifest.json, media.json, unfurls.json
	maxDocJSON      = 50 << 20  // one doc.json: no more than the sidecar holds as state (O5)
	maxDocBin       = 64 << 20  // one doc.bin
	maxDocsTotal    = 512 << 20 // every doc.json together (all are held until commit)
	maxDocState     = 50 << 20  // the sidecar's document cap
	maxAsset        = 64 << 20  // one unfurl asset
	maxNodes        = 50_000
	maxEdges        = 50_000
	ratioFloor      = 1 << 20 // entries smaller than this skip the ratio check
	maxRatio        = 100     // uncompressed / compressed, above ratioFloor
	defaultMaxBytes = 2 << 30 // LOOM_MAX_IMPORT
)

var (
	// sourceID matches ids in the archive: the source's board, media,
	// unfurl and asset ids (16 base32 characters today; looser so future
	// exporters can change them).
	sourceID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	// docID is docschema's validId.
	docID = regexp.MustCompile(`^[A-Za-z0-9_-]{6,32}$`)
	reSHA = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// entry names
	reBoardFile  = regexp.MustCompile(`^boards/([A-Za-z0-9_-]{1,64})/(doc\.json|doc\.bin)$`)
	reMediaFile  = regexp.MustCompile(`^media/([A-Za-z0-9_-]{1,64})$`)
	reUnfurlFile = regexp.MustCompile(`^unfurl-assets/([A-Za-z0-9_-]{1,64})$`)
)

// validDocID is docschema's validId: the id pattern, minus the names that
// would land on Object.prototype when the sidecar builds the doc (O7).
func validDocID(id string) bool {
	switch id {
	case "__proto__", "constructor", "prototype":
		return false
	}
	return docID.MatchString(id)
}
