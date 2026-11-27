package ids

import "testing"

func TestNew(t *testing.T) {
	seen := map[string]bool{}
	for range 1000 {
		id := New()
		if !Valid(id) {
			t.Fatalf("invalid id %q", id)
		}
		if seen[id] {
			t.Fatalf("repeat %q", id)
		}
		seen[id] = true
	}
	for _, bad := range []string{"", "AAAABBBBCCCCDDDD", "aaaabbbbccccddd", "aaaabbbbccccddd1", "aaaabbbbccccdddd0"} {
		if Valid(bad) {
			t.Errorf("%q valid", bad)
		}
	}
}
