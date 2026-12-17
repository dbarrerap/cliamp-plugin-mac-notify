package macnotify

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Config is the plugin settings read from [plugins.mac-notify].
type Config struct {
	Notifier  string
	Sound     string
	Group     string
	QueueEnd  bool
	PlayStart bool
	Debounce  time.Duration
	Art       string
	ArtOn     bool
}

// parseConfig converts cliamp's per-plugin string settings into the typed
// options of the plugin. cliamp renders TOML booleans and numbers as strings.
func parseConfig(raw map[string]string) (Config, []string) {
	cfg := Config{
		Notifier:  "auto",
		Group:     "mac-notify",
		PlayStart: true,
		Debounce:  2 * time.Second,
		Art:       "auto",
		ArtOn:     true,
	}
	var warnings []string

	if v, ok := raw["notifier"]; ok && v != "" {
		switch v {
		case "auto", "terminal-notifier", "osascript":
			cfg.Notifier = v
		default:
			warnings = append(warnings, fmt.Sprintf("mac-notify: unknown notifier %q, using \"auto\"", v))
		}
	}
	if v, ok := raw["sound"]; ok {
		cfg.Sound = v
	}
	if v, ok := raw["group"]; ok {
		// An explicitly empty group stacks notifications; an absent key keeps
		// the default group. The Lua plugin made the same distinction with nil.
		cfg.Group = v
	}
	if v, ok := raw["queue_end"]; ok {
		cfg.QueueEnd = parseBool(v, false)
	}
	if v, ok := raw["play_start"]; ok {
		cfg.PlayStart = parseBool(v, true)
	}
	if v, ok := raw["debounce"]; ok {
		cfg.Debounce = parseDebounce(v)
	}
	if v, ok := raw["art"]; ok && v != "" {
		switch v {
		case "auto", "on", "off":
			cfg.Art = v
		default:
			warnings = append(warnings, fmt.Sprintf("mac-notify: unknown art mode %q, using \"auto\"", v))
		}
	}
	cfg.ArtOn = cfg.Art != "off"
	return cfg, warnings
}

func parseBool(s string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	}
	return def
}

func parseDebounce(s string) time.Duration {
	s = strings.TrimSpace(s)
	if strings.EqualFold(s, "false") {
		return 0
	}
	secs := 2.0
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		secs = v
	} else if v, ok := leadingNumber(s); ok {
		secs = v
	}
	if secs < 0 {
		secs = 0
	}
	return time.Duration(secs * float64(time.Second))
}

// leadingNumber mirrors the Lua fallback tonumber(s:match("%d+")), which accepts
// values such as "3s".
func leadingNumber(s string) (float64, bool) {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			continue
		}
		j := i
		for j < len(s) && s[j] >= '0' && s[j] <= '9' {
			j++
		}
		v, err := strconv.ParseFloat(s[i:j], 64)
		return v, err == nil
	}
	return 0, false
}
