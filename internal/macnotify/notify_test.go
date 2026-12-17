package macnotify

import (
	"strings"
	"testing"
	"time"
)

func TestParseConfigDefaults(t *testing.T) {
	cfg, warnings := parseConfig(nil)
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if cfg.Notifier != "auto" || cfg.Group != "mac-notify" || !cfg.PlayStart ||
		cfg.QueueEnd || cfg.Debounce != 2*time.Second || cfg.Art != "auto" || !cfg.ArtOn {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestParseConfigLegacyTypesAndEmptyGroup(t *testing.T) {
	cfg, warnings := parseConfig(map[string]string{
		"notifier":   "osascript",
		"sound":      "Glass",
		"group":      "",
		"queue_end":  "true",
		"play_start": "false",
		"debounce":   "5",
		"art":        "off",
	})
	if len(warnings) != 0 {
		t.Fatalf("warnings = %v", warnings)
	}
	if cfg.Notifier != "osascript" || cfg.Sound != "Glass" || cfg.Group != "" ||
		!cfg.QueueEnd || cfg.PlayStart || cfg.Debounce != 5*time.Second || cfg.ArtOn || cfg.Art != "off" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestParseConfigWarnsForUnknownValues(t *testing.T) {
	cfg, warnings := parseConfig(map[string]string{"notifier": "bogus", "art": "sometimes"})
	if cfg.Notifier != "auto" || cfg.Art != "auto" {
		t.Fatalf("unexpected config: %+v", cfg)
	}
	if len(warnings) != 2 {
		t.Fatalf("warnings = %v", warnings)
	}
}

func TestParseDebounce(t *testing.T) {
	cases := map[string]time.Duration{
		"":      2 * time.Second,
		"false": 0,
		"0":     0,
		"-1":    0,
		"3.5":   3500 * time.Millisecond,
		"3s":    3 * time.Second,
		"abc":   2 * time.Second,
	}
	for in, want := range cases {
		if got := parseDebounce(in); got != want {
			t.Errorf("parseDebounce(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestTrackText(t *testing.T) {
	title, artist, album, ok := trackText(Track{Artist: "Band", Album: "Record"})
	if !ok || title != "Band" || artist != "" || album != "Record" {
		t.Fatalf("got %q %q %q %v", title, artist, album, ok)
	}
	if _, _, _, ok := trackText(Track{Album: "Record"}); ok {
		t.Fatal("a track without title or artist must not notify")
	}
}

func TestTerminalNotifierArgs(t *testing.T) {
	cfg := Config{Group: "mac-notify", Sound: "Glass"}
	args := terminalNotifierArgs(Message{Title: "Song", Subtitle: "Artist", Body: "Album", Image: "/tmp/x.jpg"}, cfg)
	got := strings.Join(args, "\x00")
	for _, want := range []string{"-title\x00Song", "-subtitle\x00Artist", "-message\x00Album", "-sound\x00Glass", "-group\x00mac-notify", "-contentImage\x00/tmp/x.jpg"} {
		if !strings.Contains(got, want) {
			t.Errorf("args %v missing %q", args, want)
		}
	}

	// An empty or dash-leading message falls back to the subtitle.
	args = terminalNotifierArgs(Message{Title: "Song", Subtitle: "-Artist", Body: ""}, Config{})
	if strings.Contains(strings.Join(args, "\x00"), "-message\x00·") == false {
		t.Errorf("expected placeholder body, got %v", args)
	}
	args = terminalNotifierArgs(Message{Title: "Song", Subtitle: "Artist", Body: "-Album"}, Config{})
	if !strings.Contains(strings.Join(args, "\x00"), "-message\x00Artist") {
		t.Errorf("expected subtitle to become message, got %v", args)
	}
}

func TestOsascriptEscape(t *testing.T) {
	args := osascriptArgs(Message{Title: `A "quoted" title`, Subtitle: "Artist\nName", Body: `C:\music`}, Config{Sound: `Glass`})
	if len(args) != 2 || args[0] != "-e" {
		t.Fatalf("unexpected args: %v", args)
	}
	script := args[1]
	if !strings.Contains(script, `A \"quoted\" title`) {
		t.Errorf("quotes not escaped: %s", script)
	}
	if !strings.Contains(script, `subtitle "Artist Name"`) {
		t.Errorf("control character not replaced: %s", script)
	}
	if !strings.Contains(script, `C:\\music`) {
		t.Errorf("backslash not escaped: %s", script)
	}
	if !strings.Contains(script, `sound name "Glass"`) {
		t.Errorf("sound missing: %s", script)
	}
}

func TestFileURLPath(t *testing.T) {
	path, ok := fileURLPath("file:///Users/test/My%20Cover.jpg")
	if !ok || path != "/Users/test/My Cover.jpg" {
		t.Fatalf("got %q %v", path, ok)
	}
	if _, ok := fileURLPath("https://example.org/cover.jpg"); ok {
		t.Fatal("http URL must not be treated as a file")
	}
}

func TestYouTubeID(t *testing.T) {
	cases := map[string]string{
		"https://www.youtube.com/watch?v=abcDEF_123-":   "abcDEF_123-",
		"https://youtu.be/abcDEF_123-":                  "abcDEF_123-",
		"https://www.youtube.com/shorts/abcDEF_123-":    "abcDEF_123-",
		"https://www.youtube.com/live/abcDEF_123-":      "abcDEF_123-",
		"https://music.youtube.com/watch?v=abcDEF_123-": "abcDEF_123-",
		"https://example.org/watch?v=abcDEF_123-":       "",
		"/Users/test/song.mp3":                          "",
	}
	for in, want := range cases {
		if got := youtubeID(in); got != want {
			t.Errorf("youtubeID(%q) = %q, want %q", in, got, want)
		}
	}
}
