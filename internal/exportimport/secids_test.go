package exportimport

import "testing"

func TestSecO7ReservedDocIDs(t *testing.T) {
	for _, id := range []string{"__proto__", "constructor", "prototype"} {
		if validDocID(id) {
			t.Errorf("%q accepted as a doc id", id)
		}
	}
	if !validDocID("note000001") {
		t.Error("ordinary id refused")
	}
}
