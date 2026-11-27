package boards

import "testing"

func TestSlugifyAndCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"Spring  shoot": "spring-shoot", "  Hello, World!  ": "hello-world", "Café menü": "caf-men",
		"***": "untitled", "a--b": "a-b",
	} {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
	if got, err := CleanName("  Moodboard \t two "); err != nil || got != "Moodboard two" {
		t.Errorf("CleanName: %q %v", got, err)
	}
	for _, bad := range []string{"", "   "} {
		if _, err := CleanName(bad); err == nil {
			t.Errorf("CleanName(%q) accepted", bad)
		}
	}
	long := ""
	for range 81 {
		long += "x"
	}
	if _, err := CleanName(long); err == nil {
		t.Error("81 characters accepted")
	}
}
