package exportimport

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

// Budgets a doc.json must fit before it is decoded into generic maps, where
// each tiny key costs ~100 bytes of heap (O5: 64 MiB of `"1":0` keys was
// ~650 MiB). The walk itself is a token stream, so it holds almost nothing.
// Every limit is above what the canvas writes: data and style hold a few
// fields, docs have no arrays, and only note text is long.
const (
	maxDocTokens   = 4_000_000 // keys, values and brackets in the whole doc
	maxObjectKeys  = 64        // any object but the nodes and edges maps
	maxArrayLen    = 1024
	maxDocDepth    = 32
	maxKeyBytes    = 1 << 10
	maxValueBytes  = 1 << 20  // any string but a node's text
	maxFieldsBytes = 1 << 20  // one node's (or edge's) data or style, encoded
	maxTextBytes   = 32 << 20 // a note's text
)

type budgetFrame struct {
	object  bool
	keys    int
	max     int    // most keys (objects) or elements (arrays)
	path    string // "", "nodes", "edges", "node", "edge", "fields", "other"
	start   int64  // input offset of a fields object
	nextKey string // the key whose value comes next (objects)
}

// budgetDoc walks b's tokens and refuses a doc past any budget above.
func budgetDoc(b []byte) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var stack []*budgetFrame
	tokens := 0
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("is not valid JSON")
		}
		if tokens++; tokens > maxDocTokens {
			return fmt.Errorf("has more than %d values", maxDocTokens)
		}
		var top *budgetFrame
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		// An object key: count it and remember it for the value's path.
		if top != nil && top.object && top.nextKey == "" {
			if delim, ok := tok.(json.Delim); ok && delim == '}' {
				stack = stack[:len(stack)-1]
				if top.path == "fields" && d.InputOffset()-top.start > maxFieldsBytes {
					return fmt.Errorf("has a node with more than %d bytes of data or style", maxFieldsBytes)
				}
				continue
			}
			k, _ := tok.(string)
			if len(k) > maxKeyBytes {
				return fmt.Errorf("has a key longer than %d bytes", maxKeyBytes)
			}
			if top.keys++; top.keys > top.max {
				return fmt.Errorf("has an object with more than %d keys", top.max)
			}
			top.nextKey = k
			if top.nextKey == "" {
				top.nextKey = "\x00" // the empty key
			}
			continue
		}
		// A value (or an array's end).
		key := ""
		if top != nil && top.object {
			key, top.nextKey = top.nextKey, ""
		} else if top != nil {
			if delim, ok := tok.(json.Delim); ok && delim == ']' {
				stack = stack[:len(stack)-1]
				continue
			}
			if top.keys++; top.keys > top.max {
				return fmt.Errorf("has a list with more than %d items", top.max)
			}
		}
		parent := ""
		if top != nil {
			parent = top.path
		}
		switch v := tok.(type) {
		case json.Delim:
			if len(stack) >= maxDocDepth {
				return fmt.Errorf("is nested more than %d deep", maxDocDepth)
			}
			f := &budgetFrame{object: v == '{', max: maxObjectKeys, path: "other"}
			if !f.object {
				f.max = maxArrayLen
			}
			switch {
			case top == nil:
				f.path = ""
			case parent == "" && key == "nodes":
				f.path, f.max = "nodes", maxNodes
			case parent == "" && key == "edges":
				f.path, f.max = "edges", maxEdges
			case parent == "nodes":
				f.path = "node"
			case parent == "edges":
				f.path = "edge"
			case (parent == "node" || parent == "edge") && (key == "data" || key == "style"):
				f.path, f.start = "fields", d.InputOffset()-1
			}
			stack = append(stack, f)
		case string:
			limit := maxValueBytes
			if parent == "node" && key == "text" {
				limit = maxTextBytes
			}
			if len(v) > limit {
				return fmt.Errorf("has a value longer than %d bytes", limit)
			}
		}
	}
}

// parseDoc reads and validates one doc.json.
func parseDoc(b []byte) (*doc, error) {
	if err := budgetDoc(b); err != nil {
		return nil, err
	}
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
			if !ok || !validDocID(id) {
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
			if !ok || !validDocID(id) {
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
	// A media or link node's caption. Its length is docschema's to cap (in
	// UTF-16 units, which Go does not count), as fromJSON does on import.
	if v, ok := n["caption"]; ok {
		if _, ok := v.(string); !ok {
			return fmt.Errorf("has a bad caption")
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
