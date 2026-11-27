package exportimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/Battleroid/loom/internal/ids"
)

// The docschema rules (packages/docschema/src/index.ts) in Go. docschema's
// fromJSON silently skips an invalid node, so an import checks every one
// first and refuses the archive rather than lose nodes without a word.

const schemaVersion = 1

var nodeTypes = map[string]bool{"note": true, "image": true, "video": true, "audio": true, "file": true, "link": true}

var httpURL = regexp.MustCompile(`(?i)^https?://`)

var errDangling = errors.New("points at a missing node")

// doc is a parsed projection, kept as generic JSON so fields this server
// does not know survive the round trip.
type doc struct {
	raw     map[string]any
	nodes   map[string]map[string]any
	edges   map[string]map[string]any
	dropped int // edges whose end node is gone (docschema.fromJSON drops them too)
}

func decodeJSON(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.More() {
		return fmt.Errorf("trailing data")
	}
	return nil
}

func isNum(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	f, err := n.Float64()
	return err == nil && !math.IsInf(f, 0) && !math.IsNaN(f)
}

func isObject(v any) bool { _, ok := v.(map[string]any); return ok }

// parseDoc reads and validates one doc.json.
func parseDoc(b []byte) (*doc, error) {
	var raw map[string]any
	if err := decodeJSON(b, &raw); err != nil || raw == nil {
		return nil, fmt.Errorf("is not a JSON object")
	}
	if s, ok := raw["schema"]; ok {
		n, ok := s.(json.Number)
		if !ok {
			return nil, fmt.Errorf("has a bad schema number")
		}
		if v, err := n.Int64(); err != nil || v < 1 {
			return nil, fmt.Errorf("has a bad schema number")
		} else if v > schemaVersion {
			return nil, fmt.Errorf("uses document schema %d, newer than this server supports", v)
		}
	}
	if m, ok := raw["meta"]; ok && !isObject(m) {
		return nil, fmt.Errorf("has a bad meta")
	}
	d := &doc{raw: raw, nodes: map[string]map[string]any{}, edges: map[string]map[string]any{}}
	if v, ok := raw["nodes"]; ok {
		nm, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("has a bad nodes map")
		}
		if len(nm) > maxNodes {
			return nil, fmt.Errorf("has more than %d nodes", maxNodes)
		}
		for id, n := range nm {
			obj, ok := n.(map[string]any)
			if !ok || !docID.MatchString(id) {
				return nil, fmt.Errorf("has an invalid node %q", id)
			}
			if err := validNode(obj); err != nil {
				return nil, fmt.Errorf("node %q %s", id, err)
			}
			d.nodes[id] = obj
		}
	}
	if v, ok := raw["edges"]; ok {
		em, ok := v.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("has a bad edges map")
		}
		if len(em) > maxEdges {
			return nil, fmt.Errorf("has more than %d edges", maxEdges)
		}
		for id, e := range em {
			obj, ok := e.(map[string]any)
			if !ok || !docID.MatchString(id) {
				return nil, fmt.Errorf("has an invalid edge %q", id)
			}
			if err := d.validEdge(obj); errors.Is(err, errDangling) {
				// toJSON does not filter, so a node deleted while its edge
				// lived on leaves one behind; fromJSON would drop it.
				delete(em, id)
				d.dropped++
				continue
			} else if err != nil {
				return nil, fmt.Errorf("edge %q %s", id, err)
			}
			d.edges[id] = obj
		}
	}
	return d, nil
}

func validNode(n map[string]any) error {
	t, _ := n["type"].(string)
	if !nodeTypes[t] {
		return fmt.Errorf("has an unknown type %q", t)
	}
	for _, k := range []string{"x", "y", "w", "h", "z", "rot", "at"} {
		if v, ok := n[k]; ok && !isNum(v) {
			return fmt.Errorf("has a bad %s", k)
		}
	}
	if v, ok := n["locked"]; ok {
		if _, ok := v.(bool); !ok {
			return fmt.Errorf("has a bad locked")
		}
	}
	if v, ok := n["by"]; ok {
		if _, ok := v.(string); !ok {
			return fmt.Errorf("has a bad by")
		}
	}
	if v, ok := n["style"]; ok && !isObject(v) {
		return fmt.Errorf("has a bad style")
	}
	if v, ok := n["text"]; ok {
		if _, ok := v.(string); !ok {
			return fmt.Errorf("has a bad text")
		}
	}
	data, hasData := n["data"].(map[string]any)
	if v, ok := n["data"]; ok && !hasData && v != nil {
		return fmt.Errorf("has a bad data")
	}
	switch t {
	case "note":
	case "link":
		u, _ := data["url"].(string)
		if !hasData || !httpURL.MatchString(u) {
			return fmt.Errorf("is a link without an http(s) url")
		}
		if v, ok := data["unfurlId"]; ok {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("has a bad unfurlId")
			}
		}
	default:
		if _, ok := data["mediaId"].(string); !hasData || !ok {
			return fmt.Errorf("is %s without a mediaId", t)
		}
	}
	return nil
}

func (d *doc) validEdge(e map[string]any) error {
	raw, _ := d.raw["nodes"].(map[string]any)
	for _, end := range []string{"from", "to"} {
		a, ok := e[end].(map[string]any)
		if !ok {
			return fmt.Errorf("has no %s", end)
		}
		node, _ := a["node"].(string)
		if _, ok := raw[node]; !ok || node == "" {
			return errDangling
		}
	}
	if v, ok := e["label"]; ok {
		if _, ok := v.(string); !ok {
			return fmt.Errorf("has a bad label")
		}
	}
	if v, ok := e["style"]; ok && !isObject(v) {
		return fmt.Errorf("has a bad style")
	}
	if v, ok := e["by"]; ok {
		if _, ok := v.(string); !ok {
			return fmt.Errorf("has a bad by")
		}
	}
	if v, ok := e["at"]; ok && !isNum(v) {
		return fmt.Errorf("has a bad at")
	}
	return nil
}

// remap is the id translation for one import.
type remap struct {
	authors map[string]string // source user id -> local id ("" unmatched)
	media   map[string]string // source media id -> new id
	unfurls map[string]string // source unfurl id -> local id
}

// rewrite applies m to the doc in place: authors, media and unfurl ids.
// A reference to something the archive does not carry never keeps its old
// id (it could match a real local row): a media node gets a fresh id that
// exists nowhere, so it shows as unavailable, and a link loses unfurlId.
func (d *doc) rewrite(m *remap) {
	for _, n := range d.nodes {
		n["by"] = m.authors[str(n["by"])]
		data, ok := n["data"].(map[string]any)
		if !ok {
			continue
		}
		if v, ok := data["mediaId"].(string); ok && v != "" {
			if nid, ok := m.media[v]; ok {
				data["mediaId"] = nid
			} else {
				data["mediaId"] = ids.New()
			}
		}
		if v, ok := data["unfurlId"].(string); ok {
			if nid, ok := m.unfurls[v]; ok && v != "" {
				data["unfurlId"] = nid
			} else {
				delete(data, "unfurlId")
			}
		}
	}
	for _, e := range d.edges {
		e["by"] = m.authors[str(e["by"])]
	}
}

func str(v any) string { s, _ := v.(string); return s }

func (d *doc) marshal() ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(d.raw); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// authorsOf lists the authors a doc names (for counting matches).
func (d *doc) authorsOf(into map[string]bool) {
	for _, n := range d.nodes {
		if s := strings.TrimSpace(str(n["by"])); s != "" {
			into[s] = true
		}
	}
	for _, e := range d.edges {
		if s := strings.TrimSpace(str(e["by"])); s != "" {
			into[s] = true
		}
	}
}
