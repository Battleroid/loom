package mail

import (
	"bytes"
	"embed"
	htmltemplate "html/template"
	"strings"
	texttemplate "text/template"
	"unicode"
)

//go:embed templates
var templateFS embed.FS

// Message kinds: templates/<kind>.txt defines "subject" and "text";
// templates/<kind>.html defines "body" and "footer", wrapped by layout.html.
const (
	kindInvite = "invite"
	kindShare  = "share"
	kindTest   = "test"
)

// Limits on what callers may put into a message.
const (
	MaxNote = 500 // runes of a sender's note
	maxName = 80  // runes of a person, board or site name
)

var (
	texts = map[string]*texttemplate.Template{}
	pages = map[string]*htmltemplate.Template{}
)

func init() {
	for _, k := range []string{kindInvite, kindShare, kindTest} {
		texts[k] = texttemplate.Must(texttemplate.ParseFS(templateFS, "templates/"+k+".txt"))
		pages[k] = htmltemplate.Must(htmltemplate.ParseFS(templateFS, "templates/layout.html", "templates/"+k+".html"))
	}
}

// view is what the templates see. Every field is cleaned by newView.
type view struct {
	Site, By, Board, Project, URL, Expires, Note, Access, Subject string
}

// oneLine collapses all whitespace (newlines included) to single spaces,
// drops control characters and cuts to max runes: names end up in
// subjects, where a newline would be a header injection.
func oneLine(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) && !unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	return truncate(s, max)
}

func truncate(s string, max int) string {
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

// cleanNote keeps a note's line breaks, drops control characters and cuts it
// to MaxNote runes.
func cleanNote(s string) string {
	s = strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, s)
	return truncate(strings.TrimSpace(s), MaxNote)
}

func render(kind, to string, v view) Message {
	var subj, text, page bytes.Buffer
	// The templates are embedded and the data is plain strings: an error
	// here is a programming error caught by the tests.
	if err := texts[kind].ExecuteTemplate(&subj, "subject", v); err != nil {
		panic(err)
	}
	v.Subject = oneLine(subj.String(), 200)
	if err := texts[kind].ExecuteTemplate(&text, "text", v); err != nil {
		panic(err)
	}
	if err := pages[kind].ExecuteTemplate(&page, "layout", v); err != nil {
		panic(err)
	}
	return Message{To: []string{to}, Subject: v.Subject, Text: strings.TrimLeft(text.String(), "\n"), HTML: page.String()}
}

// InviteData fills a site invitation (the admin screens).
type InviteData struct {
	Site    string // site name, "loom"
	To      string // recipient address
	By      string // who invites: a display name
	URL     string // the invitation link, with its token
	Expires string // how long it works, e.g. "7 days"; empty omits the line
	Note    string // optional words from the inviter
}

// InviteEmail is "X invited you to loom" with the link. The message goes to
// d.To only.
func InviteEmail(d InviteData) Message {
	return render(kindInvite, d.To, view{
		Site: oneLine(d.Site, maxName), By: oneLine(d.By, maxName), URL: d.URL,
		Expires: oneLine(d.Expires, maxName), Note: cleanNote(d.Note),
	})
}

// ShareData fills a "X shared a board with you" message.
type ShareData struct {
	Site    string
	To      string
	By      string // the sharer's display name
	Board   string
	Project string // optional
	URL     string // a share link, or the board's page for a member
	// Access is one plain sentence about what the recipient can do, such as
	// "Anyone with this link can view the board." Fixed text, never user input.
	Access string
	Note   string
}

// BoardSharedEmail is the message for an emailed share link or an added
// member. The message goes to d.To only.
func BoardSharedEmail(d ShareData) Message {
	return render(kindShare, d.To, view{
		Site: oneLine(d.Site, maxName), By: oneLine(d.By, maxName), Board: oneLine(d.Board, maxName),
		Project: oneLine(d.Project, maxName), URL: d.URL, Access: d.Access, Note: cleanNote(d.Note),
	})
}

// TestEmail is the message the admin's "Send test email" sends.
func TestEmail(site, to string) Message {
	return render(kindTest, to, view{Site: oneLine(site, maxName)})
}
