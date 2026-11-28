package library

import (
	"encoding/json"
	"math"
	"strings"
	"unicode/utf8"
)

// Node is a NodeJSON (packages/docschema) as the library keeps it: no
// position, layer, author or time, which placing fills in. Every other
// field the canvas wrote is kept as is, unknown data keys included (a
// caption and its style, for one), within the caps below.
type Node map[string]any

// Caps on a saved node. The request body is 1 MiB at most anyway.
const (
	maxText    = 200_000 // a note's text, in characters
	maxCaption = 2_000   // a media or link node's caption (docschema caps it the same)
	maxData    = 64 << 10
	maxStyle   = 4 << 10
	maxSide    = 100_000.0
)

// nodeTypes are the docschema node types, which are also item kinds.
var nodeTypes = map[string]bool{"note": true, "image": true, "video": true, "audio": true, "file": true, "link": true}

// parseNode reads a node posted by the canvas. ok is false for anything
// that is not a node of a known type.
func parseNode(raw json.RawMessage) (Node, bool) {
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil || in == nil {
		return nil, false
	}
	typ, _ := in["type"].(string)
	if !nodeTypes[typ] {
		return nil, false
	}
	n := Node{"type": typ, "w": side(in["w"], 240), "h": side(in["h"], 160), "rot": angle(in["rot"]), "locked": false, "style": map[string]any{}}
	if st, ok := in["style"].(map[string]any); ok && size(st) <= maxStyle {
		n["style"] = st
	}
	if typ == "note" {
		t, _ := in["text"].(string)
		n["text"] = capRunes(t, maxText)
	}
	if c, ok := in["caption"].(string); ok && c != "" {
		n["caption"] = capRunes(c, maxCaption)
	}
	d, _ := in["data"].(map[string]any)
	if d == nil {
		d = map[string]any{}
	}
	if typ != "note" && size(d) > maxData {
		return nil, false
	}
	if typ != "note" {
		n["data"] = d
	} else if len(d) > 0 && size(d) <= maxData {
		n["data"] = d
	}
	return n, true
}

func size(v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return math.MaxInt
	}
	return len(b)
}

func side(v any, def float64) float64 {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || f < 1 {
		return def
	}
	return math.Min(math.Round(f*100)/100, maxSide)
}

func angle(v any) float64 {
	f, ok := v.(float64)
	if !ok || math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return math.Round(math.Mod(f, 360)*100) / 100
}

func capRunes(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

// data is the node's data object (never nil for non-notes).
func (n Node) data() map[string]any {
	d, _ := n["data"].(map[string]any)
	if d == nil {
		d = map[string]any{}
		n["data"] = d
	}
	return d
}

func (n Node) typ() string { s, _ := n["type"].(string); return s }

func (n Node) str(key string) string { s, _ := n[key].(string); return s }

func (n Node) dataStr(key string) string { s, _ := n.data()[key].(string); return s }

// clone is a deep copy (the stored JSON is the source of truth).
func (n Node) clone() Node {
	b, _ := json.Marshal(n)
	var out Node
	_ = json.Unmarshal(b, &out)
	return out
}

// title is a one-line name for a note: its first non-empty line, without
// markdown heading or list marks.
func noteTitle(text string) string {
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "#>*-+ "))
		if line != "" {
			return capRunes(line, 120)
		}
	}
	return "Note"
}
