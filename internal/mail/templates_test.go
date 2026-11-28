package mail

import (
	"strings"
	"testing"
)

func TestInviteEmail(t *testing.T) {
	m := InviteEmail(InviteData{Site: "loom", To: "ann@example.com", By: "Riley", URL: "https://loom.example.com/invite#t=abc", Expires: "7 days", Note: "See you there"})
	if m.Subject != "Riley invited you to loom" {
		t.Errorf("subject %q", m.Subject)
	}
	if len(m.To) != 1 || m.To[0] != "ann@example.com" {
		t.Errorf("to %v", m.To)
	}
	for _, want := range []string{"https://loom.example.com/invite#t=abc", "7 days", "See you there", "Riley"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("text lacks %q:\n%s", want, m.Text)
		}
	}
	if !strings.Contains(m.HTML, `href="https://loom.example.com/invite#t=abc"`) || !strings.Contains(m.HTML, "<html") {
		t.Errorf("html:\n%s", m.HTML)
	}
}

func TestBoardSharedEmail(t *testing.T) {
	m := BoardSharedEmail(ShareData{Site: "loom", To: "bo@example.com", By: "Ann", Board: "Moodboard", Project: "Spring", URL: "https://loom.example.com/s/tok", Access: "Anyone with this link can view the board."})
	if m.Subject != "Ann shared “Moodboard” with you" {
		t.Errorf("subject %q", m.Subject)
	}
	for _, want := range []string{"https://loom.example.com/s/tok", "Moodboard", "Spring", "can view the board"} {
		if !strings.Contains(m.Text, want) || !strings.Contains(m.HTML, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(m.Text, "\n\n\n\n") {
		t.Errorf("text has runs of blank lines:\n%s", m.Text)
	}
	// With no note and no project, neither leaves an empty hole.
	m = BoardSharedEmail(ShareData{Site: "loom", To: "bo@example.com", By: "Ann", Board: "B", URL: "https://loom.example.com/b/x", Access: "Fixed."})
	if strings.Contains(m.HTML, "border-left") || strings.Contains(m.Text, "(in ") {
		t.Error("an absent note or project leaves a trace")
	}
}

func TestTestEmail(t *testing.T) {
	m := TestEmail("loom", "root@example.com")
	if m.Subject == "" || m.Text == "" || m.HTML == "" || m.To[0] != "root@example.com" {
		t.Errorf("%+v", m)
	}
}

// Everything a person typed is escaped in the HTML part, and nothing a person
// typed can add a header line to the subject.
func TestTemplatesEscapeAndSanitise(t *testing.T) {
	evil := `<script>alert(1)</script><img src=x onerror=y>`
	m := BoardSharedEmail(ShareData{
		Site: "loom", To: "a@example.com",
		By:    "Mallory\r\nBcc: victim@example.com",
		Board: "Board " + evil, Project: evil, Note: evil + "\nline two",
		URL: "https://loom.example.com/s/t", Access: "x",
	})
	if strings.Contains(m.HTML, "<script>") || strings.Contains(m.HTML, "<img src=x") {
		t.Errorf("unescaped markup in HTML:\n%s", m.HTML)
	}
	if !strings.Contains(m.HTML, "&lt;script&gt;") {
		t.Error("the escaped form should be present")
	}
	if strings.ContainsAny(m.Subject, "\r\n") {
		t.Errorf("subject has a line break: %q", m.Subject)
	}
	if !strings.Contains(m.Text, "line two") {
		t.Error("note line breaks lost in the text part")
	}
	// A hostile link scheme never becomes a clickable href.
	m = BoardSharedEmail(ShareData{Site: "loom", To: "a@example.com", By: "A", Board: "B", URL: "javascript:alert(1)", Access: "x"})
	if strings.Contains(m.HTML, `href="javascript:`) {
		t.Error("javascript: URL in an href")
	}
}

func TestLimits(t *testing.T) {
	long := strings.Repeat("é", 2000)
	m := InviteEmail(InviteData{Site: "loom", To: "a@example.com", By: long, URL: "https://x.example/i", Note: long})
	if n := len([]rune(m.Subject)); n > 200 {
		t.Errorf("subject has %d runes", n)
	}
	if got := len([]rune(cleanNote(long))); got != MaxNote {
		t.Errorf("note cut to %d runes, want %d", got, MaxNote)
	}
	if cleanNote("a\x00b\x07c\r\nd") != "abc\nd" {
		t.Errorf("control characters survive: %q", cleanNote("a\x00b\x07c\r\nd"))
	}
}
