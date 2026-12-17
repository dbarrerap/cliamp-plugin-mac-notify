package macnotify

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

// Track is the subset of the cliamp track payload the plugin uses.
type Track struct {
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Album       string `json:"album"`
	Path        string `json:"path"`
	AlbumArtURL string `json:"album_art_url"`
	Stream      bool   `json:"stream"`
}

// Message is one desktop notification.
type Message struct {
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Body     string `json:"body"`
	Image    string `json:"image,omitempty"`
}

func trackText(t Track) (title, subtitle, body string, ok bool) {
	title, subtitle, body = t.Title, t.Artist, t.Album
	if title != "" {
		return title, subtitle, body, true
	}
	if subtitle == "" {
		return "", "", "", false
	}
	return subtitle, "", body, true
}

func asEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func osascriptArgs(msg Message, cfg Config) []string {
	script := `display notification "` + asEscape(msg.Body) + `" with title "` + asEscape(msg.Title) + `"`
	if msg.Subtitle != "" {
		script += ` subtitle "` + asEscape(msg.Subtitle) + `"`
	}
	if cfg.Sound != "" {
		script += ` sound name "` + asEscape(cfg.Sound) + `"`
	}
	return []string{"-e", script}
}

// usableMsg reports whether terminal-notifier accepts a message: it rejects
// an empty body and one that starts with a dash.
func usableMsg(s string) bool {
	return strings.TrimSpace(s) != "" && !strings.HasPrefix(s, "-")
}

func terminalNotifierArgs(msg Message, cfg Config) []string {
	title, subtitle, body, image := msg.Title, msg.Subtitle, msg.Body, msg.Image
	if !usableMsg(body) {
		if usableMsg(subtitle) {
			body = subtitle
			subtitle = ""
		} else {
			body = "·"
		}
	}
	args := []string{"-title", title}
	if subtitle != "" {
		args = append(args, "-subtitle", subtitle)
	}
	args = append(args, "-message", body)
	if cfg.Sound != "" {
		args = append(args, "-sound", cfg.Sound)
	}
	if cfg.Group != "" {
		args = append(args, "-group", cfg.Group)
	}
	if image != "" {
		args = append(args, "-contentImage", image)
	}
	return args
}

var schemeRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

func isLocal(path string) bool {
	return path != "" && !schemeRE.MatchString(path)
}

// fileURLPath returns the local path of a file:// album_art_url.
func fileURLPath(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	if u.Path == "" {
		return "", false
	}
	if host := u.Hostname(); host != "" && host != "localhost" {
		return "//" + host + u.Path, true
	}
	return u.Path, true
}

// youtubeID extracts the video ID of a YouTube URL. The plugin uses it when
// cliamp supplies no album_art_url for a YouTube track.
func youtubeID(raw string) string {
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "youtu.be" || strings.HasSuffix(host, ".youtu.be"):
		part := strings.Trim(u.Path, "/")
		if i := strings.IndexByte(part, '/'); i >= 0 {
			part = part[:i]
		}
		return videoID(part)
	case host == "youtube.com" || strings.HasSuffix(host, ".youtube.com"):
		if id := videoID(u.Query().Get("v")); id != "" {
			return id
		}
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		if len(parts) >= 2 && (parts[0] == "shorts" || parts[0] == "live") {
			return videoID(parts[1])
		}
	}
	return ""
}

func videoID(s string) string {
	if s == "" {
		return ""
	}
	for _, r := range s {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_' && r != '-' {
			return ""
		}
	}
	return s
}
