package macnotify

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type fakeExec struct {
	ID      int64
	Binary  string
	Args    []string
	Timeout float64
}

type fakeHost struct {
	config        map[string]string
	track         Track
	now           int64
	stored        map[string]json.RawMessage
	logs          []string
	execs         []fakeExec
	execErr       map[string]error
	alive         map[int64]bool
	nextID        int64
	timers        map[string]float64
	timerCancels  int
	fs            map[string]bool
	written       map[string]string
	notifications []map[string]string
}

func newFake() *fakeHost {
	return &fakeHost{
		config:  map[string]string{},
		now:     1_000_000,
		stored:  map[string]json.RawMessage{},
		execErr: map[string]error{},
		alive:   map[int64]bool{},
		timers:  map[string]float64{},
		fs:      map[string]bool{},
		written: map[string]string{},
	}
}

func put(dst, value any) error {
	if dst == nil {
		return nil
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}

func (f *fakeHost) Call(method string, params, result any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	switch method {
	case "config":
		return put(result, f.config)
	case "time":
		return put(result, f.now)
	case "log":
		var p struct{ Level, Message string }
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		f.logs = append(f.logs, p.Level+": "+p.Message)
		return nil
	case "track.get":
		return put(result, f.track)
	case "store.get":
		var p struct{ Key string }
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		raw := f.stored[p.Key]
		if raw == nil {
			raw = json.RawMessage("null")
		}
		return json.Unmarshal(raw, result)
	case "store.set":
		var p struct {
			Key   string
			Value json.RawMessage
		}
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		f.stored[p.Key] = p.Value
		return put(result, true)
	case "exec.run":
		var p struct {
			Binary  string
			Args    []string
			Timeout float64
		}
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		if err := f.execErr[p.Binary]; err != nil {
			return err
		}
		f.nextID++
		f.alive[f.nextID] = true
		f.execs = append(f.execs, fakeExec{ID: f.nextID, Binary: p.Binary, Args: p.Args, Timeout: p.Timeout})
		return put(result, map[string]any{"id": f.nextID})
	case "exec.cancel":
		var p struct{ ID int64 }
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		wasAlive := f.alive[p.ID]
		f.alive[p.ID] = false
		return put(result, wasAlive)
	case "exec.alive":
		var p struct{ ID int64 }
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		return put(result, f.alive[p.ID])
	case "timer.after":
		var p struct {
			ID      string
			Seconds float64
		}
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		f.timers[p.ID] = p.Seconds
		return put(result, true)
	case "timer.cancel":
		var p struct{ ID string }
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		delete(f.timers, p.ID)
		f.timerCancels++
		return put(result, true)
	case "fs.exists":
		var p struct{ Path string }
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		return put(result, f.fs[p.Path])
	case "fs.mkdir":
		return put(result, true)
	case "fs.write":
		var p struct {
			Path    string
			Content string
		}
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		f.fs[p.Path] = true
		f.written[p.Path] = p.Content
		return put(result, true)
	case "notify":
		var p map[string]string
		if err := json.Unmarshal(data, &p); err != nil {
			return err
		}
		f.notifications = append(f.notifications, p)
		return put(result, true)
	}
	return fmt.Errorf("fake host: unsupported method %s", method)
}

func call(t *testing.T, h *Handler, method string, params any) (any, error) {
	t.Helper()
	if params == nil {
		params = struct{}{}
	}
	data, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	return h.Handle(method, data)
}

func finishExec(t *testing.T, h *Handler, f *fakeHost, id int64, code int) {
	t.Helper()
	f.alive[id] = false
	data := json.RawMessage(fmt.Sprintf(`{"id":%d,"code":%d}`, id, code))
	if _, err := h.Handle("exec.exit", data); err != nil {
		t.Fatal(err)
	}
}

func trackChange(t *testing.T, h *Handler, title, artist, album, path, art string) {
	t.Helper()
	if _, err := call(t, h, "track.change", map[string]any{
		"title":         title,
		"artist":        artist,
		"album":         album,
		"path":          path,
		"album_art_url": art,
	}); err != nil {
		t.Fatal(err)
	}
}

func lastExec(f *fakeHost) fakeExec {
	return f.execs[len(f.execs)-1]
}

func argsContain(args []string, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func TestDebounceCoalescesFastSkips(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "2", "art": "off"}
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h, "A", "Band", "Album", "/music/a.mp3", "")
	f.now += 500
	trackChange(t, h, "B", "Band", "Album", "/music/b.mp3", "")
	f.now += 500
	trackChange(t, h, "C", "Band", "Album", "/music/c.mp3", "")
	if len(f.execs) != 0 {
		t.Fatalf("debounce must delay notifications, got %v", f.execs)
	}
	if f.timers[timerID] != 2 {
		t.Fatalf("timer interval = %v, want 2", f.timers[timerID])
	}
	f.now += 2000
	if _, err := call(t, h, "timer", map[string]string{"id": timerID}); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 1 || f.execs[0].Binary != "terminal-notifier" {
		t.Fatalf("execs = %v", f.execs)
	}
	if !argsContain(f.execs[0].Args, "C") {
		t.Fatalf("expected final track C, args = %v", f.execs[0].Args)
	}
}

func TestPlaybackStartTransitionAndDedup(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0", "art": "off"}
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	state := map[string]any{"status": "playing", "title": "Song", "artist": "Band", "album": "Album", "path": "/music/song.mp3"}
	if _, err := call(t, h, "playback.state", state); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 0 {
		t.Fatalf("the first playback.state must only record the baseline: %v", f.execs)
	}
	state["status"] = "paused"
	if _, err := call(t, h, "playback.state", state); err != nil {
		t.Fatal(err)
	}
	state["status"] = "playing"
	if _, err := call(t, h, "playback.state", state); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 1 {
		t.Fatalf("expected one notification on pause -> play, got %v", f.execs)
	}
	finishExec(t, h, f, f.execs[0].ID, 0)

	// The same path announced by track.change and playback.state within two
	// seconds is the same transition.
	f.now += 500
	trackChange(t, h, "Song", "Band", "Album", "/music/song.mp3", "")
	if len(f.execs) != 1 {
		t.Fatalf("track.change within two seconds should be deduplicated: %v", f.execs)
	}
	f.now += 2500
	trackChange(t, h, "Song", "Band", "Album", "/music/song.mp3", "")
	if len(f.execs) != 2 {
		t.Fatalf("expected track.change notification after the dedup window, got %v", f.execs)
	}
	finishExec(t, h, f, f.execs[1].ID, 0)
	f.now += 500
	state["status"] = "paused"
	if _, err := call(t, h, "playback.state", state); err != nil {
		t.Fatal(err)
	}
	state["status"] = "playing"
	if _, err := call(t, h, "playback.state", state); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 2 {
		t.Fatalf("playback.state should be deduplicated, got %v", f.execs)
	}
}

func TestStopCancelsPendingDebounce(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "2", "art": "off"}
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h, "A", "Band", "Album", "/music/a.mp3", "")
	if _, err := call(t, h, "playback.stop", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, h, "timer", map[string]string{"id": timerID}); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 0 {
		t.Fatalf("stopped track must not notify: %v", f.execs)
	}
}

func TestQueueEnd(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0", "art": "off", "queue_end": "true"}
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, h, "queue.end", map[string]any{"title": "Song", "artist": "Band", "album": "Album"}); err != nil {
		t.Fatal(err)
	}
	if len(f.execs) != 1 || !argsContain(f.execs[0].Args, "Playlist finished") || !argsContain(f.execs[0].Args, "Band") {
		t.Fatalf("execs = %v", f.execs)
	}
}

func TestLocalAlbumArtURLIsUsedDirectly(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0"}
	f.fs["/Users/test/My Cover.jpg"] = true
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h, "Song", "Band", "Album", "/Users/test/song.mp3", "file:///Users/test/My%20Cover.jpg")
	if len(f.execs) != 1 || f.execs[0].Binary != "terminal-notifier" {
		t.Fatalf("execs = %v", f.execs)
	}
	if !argsContain(f.execs[0].Args, "/Users/test/My Cover.jpg") {
		t.Fatalf("cover missing from args: %v", f.execs[0].Args)
	}
}

func TestLocalCoverExtractionAndNoneMarker(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0"}
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h, "Song", "Band", "Album", "/music/song.mp3", "")
	if len(f.execs) != 1 || f.execs[0].Binary != "ffmpeg" {
		t.Fatalf("execs = %v", f.execs)
	}
	if !argsContain(f.execs[0].Args, "/music/song.mp3") {
		t.Fatalf("ffmpeg input missing: %v", f.execs[0].Args)
	}
	finishExec(t, h, f, f.execs[0].ID, 1)
	if len(f.execs) != 2 || f.execs[1].Binary != "terminal-notifier" {
		t.Fatalf("expected notification after art failure: %v", f.execs)
	}
	if argsContain(f.execs[1].Args, "-contentImage") {
		t.Fatalf("failed art must not add -contentImage: %v", f.execs[1].Args)
	}
	var markers []string
	for path := range f.written {
		if strings.HasSuffix(path, ".none") {
			markers = append(markers, path)
		}
	}
	if len(markers) != 1 {
		t.Fatalf("expected one .none marker, got %v", f.written)
	}
}

func TestYouTubeThumbnailFallback(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0"}
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h, "Song", "Band", "Album", "https://www.youtube.com/watch?v=abcDEF_123-", "")
	if len(f.execs) != 1 || f.execs[0].Binary != "ffmpeg" {
		t.Fatalf("execs = %v", f.execs)
	}
	if !argsContain(f.execs[0].Args, "https://i.ytimg.com/vi/abcDEF_123-/hqdefault.jpg") {
		t.Fatalf("thumbnail URL missing: %v", f.execs[0].Args)
	}
	out := f.execs[0].Args[len(f.execs[0].Args)-1]
	f.fs[out] = true
	finishExec(t, h, f, f.execs[0].ID, 0)
	if len(f.execs) != 2 || f.execs[1].Binary != "terminal-notifier" {
		t.Fatalf("execs = %v", f.execs)
	}
	if !argsContain(f.execs[1].Args, out) {
		t.Fatalf("content image missing: %v", f.execs[1].Args)
	}
}

func TestBackendSpawnFailureFallsBackToOsascript(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0", "art": "off"}
	f.execErr["terminal-notifier"] = errors.New("binary not in allowlist: terminal-notifier")
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h, "Song", "Band", "Album", "/music/song.mp3", "")
	if len(f.execs) != 1 || f.execs[0].Binary != "osascript" {
		t.Fatalf("execs = %v", f.execs)
	}
	if !strings.Contains(f.execs[0].Args[1], `display notification "Album" with title "Song" subtitle "Band"`) {
		t.Fatalf("osascript args = %v", f.execs[0].Args)
	}
}

func TestAllBackendsFailFallsBackToHostNotify(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0", "art": "off"}
	f.execErr["terminal-notifier"] = errors.New("binary not in allowlist: terminal-notifier")
	f.execErr["osascript"] = errors.New("binary not in allowlist: osascript")
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h, "Song", "Band", "Album", "/music/song.mp3", "")
	if len(f.notifications) != 1 {
		t.Fatalf("notifications = %v", f.notifications)
	}
	if f.notifications[0]["title"] != "Song" || f.notifications[0]["body"] != "Band" {
		t.Fatalf("unexpected fallback: %v", f.notifications[0])
	}
	if !strings.Contains(strings.Join(f.logs, "\n"), "allowed_binaries") {
		t.Fatalf("expected allowlist hint in logs: %v", f.logs)
	}
}

func TestPendingProcessSurvivesHandlerRestart(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0", "art": "off"}
	h1 := New(f)
	if _, err := call(t, h1, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	trackChange(t, h1, "Song", "Band", "Album", "/music/song.mp3", "")
	if len(f.execs) != 1 {
		t.Fatalf("execs = %v", f.execs)
	}
	// A new instance sees the pending notification in the store and can still
	// fall back when the first backend exits with an error.
	h2 := New(f)
	finishExec(t, h2, f, f.execs[0].ID, 1)
	if len(f.execs) != 2 || f.execs[1].Binary != "osascript" {
		t.Fatalf("execs = %v", f.execs)
	}
}

func TestTestCommand(t *testing.T) {
	f := newFake()
	f.config = map[string]string{"debounce": "0", "art": "off"}
	f.track = Track{Title: "Song", Artist: "Band", Path: "/music/song.mp3"}
	h := New(f)
	if _, err := call(t, h, "app.start", nil); err != nil {
		t.Fatal(err)
	}
	result, err := call(t, h, "command.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	if result != "notification requested" {
		t.Fatalf("result = %v", result)
	}
	if len(f.execs) != 1 || !argsContain(f.execs[0].Args, "mac-notify") {
		t.Fatalf("execs = %v", f.execs)
	}
}
