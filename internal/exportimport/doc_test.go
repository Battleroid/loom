package exportimport

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The Go copy of docschema's node types must follow the TypeScript one.
func TestNodeTypesMatchDocschema(t *testing.T) {
	b, err := os.ReadFile("../../packages/docschema/src/index.ts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`NODE_TYPES: readonly NodeType\[\] = \[([^\]]*)\]`).FindSubmatch(b)
	if m == nil {
		t.Fatal("NODE_TYPES not found in docschema")
	}
	var ts []string
	for _, s := range strings.Split(string(m[1]), ",") {
		if s = strings.Trim(strings.TrimSpace(s), `"'`); s != "" {
			ts = append(ts, s)
		}
	}
	var gos []string
	for k := range nodeTypes {
		gos = append(gos, k)
	}
	sort.Strings(ts)
	sort.Strings(gos)
	if strings.Join(ts, ",") != strings.Join(gos, ",") {
		t.Fatalf("docschema has %v, the importer %v", ts, gos)
	}
}
