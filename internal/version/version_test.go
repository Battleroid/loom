package version

import "testing"

func TestString(t *testing.T) {
	v, c := Version, Commit
	t.Cleanup(func() { Version, Commit = v, c })
	Version, Commit = "0.1.2", "0123456789abcdef"
	if got := String(); got != "0.1.2 (0123456)" {
		t.Fatalf("String() = %q", got)
	}
	Commit = "abc"
	if got := Short(); got != "abc" {
		t.Fatalf("Short() = %q", got)
	}
}
