package unfurl

// The export and import API (M6, internal/exportimport): where asset files
// live, the cache key a URL is stored under, and the same type checks the
// re-hoster applies to a downloaded file.

import (
	"path/filepath"
)

// AssetPath is where asset id's bytes live under filesDir (LOOM_DATA_DIR/files).
func AssetPath(filesDir, id string) string {
	return filepath.Join(filesDir, "unfurl", id[:2], id)
}

// URLKey is the url_key a classified URL is cached under.
func URLKey(t Target) string { return hashKey(t.Key) }

// PrivateKey is the url_key of an imported preview (with imported = 1): it
// is never a sha256 hex, so no lookup by URL ever finds the row.
func PrivateKey(id string) string { return "imp:" + id }

// SniffAsset checks b as an asset of kind (image, video or icon) the way
// the re-hoster does, and returns its type ("" when loom would not host
// it) and, for pictures, its size from the header.
func SniffAsset(kind string, b []byte) (mime string, w, h int) {
	switch kind {
	case "video":
		return sniffVideo(b), 0, 0
	case "image", "icon":
		mime = sniffImage(b, kind == "icon")
		if mime != "" {
			w, h = imageSize(b, mime)
		}
		return mime, w, h
	}
	return "", 0, 0
}

// MaxAssetImage is the largest image or icon loom re-hosts; an import
// holds an archive's assets to the same cap.
const MaxAssetImage = maxAssetImage

// MaxAssetTotal is what one preview's images and icon may take together
// (its one video comes on top, up to LOOM_MAX_UNFURL_VIDEO).
const MaxAssetTotal = maxAssetTotal
