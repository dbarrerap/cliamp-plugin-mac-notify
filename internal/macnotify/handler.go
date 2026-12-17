package macnotify

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	storeKey   = "state"
	timerID    = "mac-notify.debounce"
	artDir     = "/tmp/cliamp-mac-notify"
	dedupMS    = int64(2000)
	maxDataURL = 200_000 // keep the ffmpeg argument well below ARG_MAX
)

// Host is the subset of cliamp host calls the plugin uses.
type Host interface {
	Call(method string, params, result any) error
}

// State is persisted in the per-plugin store so timers and asynchronous
// process events keep working after cliamp recreates the Wasm instance.
type State struct {
	Generation    int64                     `json:"generation,omitempty"`
	LastPath      string                    `json:"last_path,omitempty"`
	LastAtMS      int64                     `json:"last_at_ms,omitempty"`
	PendingTrack  *Track                    `json:"pending_track,omitempty"`
	PrevStatus    string                    `json:"prev_status,omitempty"`
	PrevStatusSet bool                      `json:"prev_status_set,omitempty"`
	PendingNotify map[string]*PendingNotify `json:"pending_notify,omitempty"`
	PendingArt    map[string]*PendingArt    `json:"pending_art,omitempty"`
}

type PendingNotify struct {
	ID       int64    `json:"id"`
	Message  Message  `json:"message"`
	Backends []string `json:"backends"`
	Next     int      `json:"next"`
	Current  string   `json:"current"`
}

type PendingArt struct {
	ID         int64   `json:"id"`
	Message    Message `json:"message"`
	Generation int64   `json:"generation"`
	Output     string  `json:"output"`
	NonePath   string  `json:"none_path,omitempty"`
}

// Handler implements the plugin protocol.
type Handler struct {
	host      Host
	cfg       *Config
	warned    map[string]bool
	active    string
	mkdirDone bool
	// The diagnostic host has no persistent store. Fall back to memory there
	// (and if the store ever fails) instead of failing every event.
	memOnly bool
	mem     State
}

func New(host Host) *Handler {
	return &Handler{host: host, warned: make(map[string]bool)}
}

func (h *Handler) Handle(method string, params json.RawMessage) (any, error) {
	// Process output events are only noise for this plugin; avoid touching the
	// store for every line of ffmpeg or notifier output.
	if method == "exec.stdout" || method == "exec.stderr" {
		return nil, nil
	}
	if err := h.ensureConfig(); err != nil {
		return nil, err
	}
	state, err := h.loadState()
	if err != nil {
		return nil, err
	}
	result, dispatchErr := h.dispatch(method, params, &state)
	if saveErr := h.saveState(state); saveErr != nil && dispatchErr == nil {
		dispatchErr = saveErr
	}
	if dispatchErr != nil {
		return nil, dispatchErr
	}
	return result, nil
}

func (h *Handler) ensureConfig() error {
	if h.cfg != nil {
		return nil
	}
	var raw map[string]string
	if err := h.host.Call("config", struct{}{}, &raw); err != nil {
		return err
	}
	cfg, warnings := parseConfig(raw)
	h.cfg = &cfg
	for _, w := range warnings {
		h.warnOnce(w)
	}
	return nil
}

func (h *Handler) dispatch(method string, params json.RawMessage, state *State) (any, error) {
	switch method {
	case "app.start":
		h.start(state)
	case "app.quit":
		h.cancelTimer(state)
		h.cancelArt(state)
	case "track.change":
		return nil, h.onTrackChange(state, params)
	case "playback.state":
		return nil, h.onPlaybackState(state, params)
	case "playback.stop":
		h.cancelTimer(state)
	case "queue.end":
		return nil, h.onQueueEnd(state, params)
	case "timer":
		return nil, h.onTimer(state, params)
	case "exec.exit":
		return nil, h.onExecExit(state, params)
	case "command.test":
		return h.onTest(state)
	}
	return nil, nil
}

func (h *Handler) start(state *State) {
	h.cancelTimer(state)
	state.LastPath = ""
	state.LastAtMS = 0
	state.PendingTrack = nil
	state.PrevStatus = ""
	state.PrevStatusSet = false
	state.PendingArt = nil
	state.PendingNotify = nil
}

func (h *Handler) onTrackChange(state *State, params json.RawMessage) error {
	var t Track
	if err := json.Unmarshal(params, &t); err != nil {
		return nil
	}
	if _, _, _, ok := trackText(t); !ok {
		return nil
	}
	if h.recentlyAnnounced(state, t.Path) {
		return nil
	}
	if h.cfg.Debounce <= 0 {
		return h.announceNow(state, t)
	}
	h.cancelTimer(state)
	state.PendingTrack = &t
	secs := h.cfg.Debounce.Seconds()
	if err := h.host.Call("timer.after", map[string]any{"id": timerID, "seconds": secs}, nil); err != nil {
		h.warnOnce("mac-notify: debounce timer failed: " + err.Error() + ", notifying now")
		state.PendingTrack = nil
		return h.announceNow(state, t)
	}
	return nil
}

func (h *Handler) onPlaybackState(state *State, params json.RawMessage) error {
	var ev struct {
		Track
		Status string `json:"status"`
	}
	if err := json.Unmarshal(params, &ev); err != nil {
		return nil
	}
	hadPrev := state.PrevStatusSet
	prev := state.PrevStatus
	state.PrevStatus = ev.Status
	state.PrevStatusSet = true
	if !h.cfg.PlayStart {
		return nil
	}
	// Only a transition into playing notifies, not seeks or volume changes
	// while already playing and not the first state event after plugin load.
	if ev.Status != "playing" || !hadPrev || prev == "" || prev == "playing" {
		return nil
	}
	if state.PendingTrack != nil {
		if state.PendingTrack.Path == ev.Path {
			return nil // the pending debounce timer announces this track
		}
		h.cancelTimer(state) // stale pending from an older track
	}
	if _, _, _, ok := trackText(ev.Track); !ok {
		return nil
	}
	return h.announceNow(state, ev.Track)
}

func (h *Handler) onQueueEnd(state *State, params json.RawMessage) error {
	h.cancelTimer(state)
	if !h.cfg.QueueEnd {
		return nil
	}
	var t Track
	if err := json.Unmarshal(params, &t); err != nil {
		return nil
	}
	title, artist, album, ok := trackText(t)
	if !ok {
		title, artist = "", ""
	}
	body := artist
	if body == "" {
		body = album
	}
	msg := Message{Title: "Playlist finished", Subtitle: title, Body: body}
	return h.announce(state, t, msg)
}

func (h *Handler) onTimer(state *State, params json.RawMessage) error {
	var ev struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(params, &ev); err != nil || ev.ID != timerID {
		return nil
	}
	t := state.PendingTrack
	if t == nil {
		return nil
	}
	state.PendingTrack = nil
	return h.announceNow(state, *t)
}

func (h *Handler) onExecExit(state *State, params json.RawMessage) error {
	var ev struct {
		ID   int64 `json:"id"`
		Code int64 `json:"code"`
	}
	if err := json.Unmarshal(params, &ev); err != nil {
		return nil
	}
	key := strconv.FormatInt(ev.ID, 10)
	if pn, ok := state.PendingNotify[key]; ok {
		delete(state.PendingNotify, key)
		if ev.Code == 0 {
			return nil
		}
		h.warnOnce("mac-notify " + pn.Current + " exited with code " + strconv.FormatInt(ev.Code, 10))
		if h.active == pn.Current {
			h.active = ""
		}
		if pn.Next >= len(pn.Backends) {
			return h.noBackend(state, pn.Message, []string{pn.Current + " exited with code " + strconv.FormatInt(ev.Code, 10)})
		}
		return h.tryBackends(state, pn.Message, pn.Backends, pn.Next)
	}
	if pa, ok := state.PendingArt[key]; ok {
		delete(state.PendingArt, key)
		if pa.Generation != state.Generation {
			return nil // superseded by a newer announcement
		}
		msg := pa.Message
		if ev.Code == 0 && h.exists(pa.Output) {
			msg.Image = pa.Output
		} else if pa.NonePath != "" {
			h.writeMarker(pa.NonePath)
		}
		return h.startNotify(state, msg)
	}
	return nil
}

func (h *Handler) onTest(state *State) (any, error) {
	var t Track
	// The diagnostic host may not provide a track; the text notification still
	// works and art is simply omitted.
	_ = h.host.Call("track.get", struct{}{}, &t)
	msg := Message{Title: "mac-notify", Subtitle: "Test", Body: "Notification from cliamp"}
	return "notification requested", h.announce(state, t, msg)
}

func (h *Handler) announceNow(state *State, t Track) error {
	if h.recentlyAnnounced(state, t.Path) {
		return nil
	}
	if t.Path != "" {
		state.LastPath = t.Path
		state.LastAtMS = h.nowMS()
	}
	return h.announce(state, t, trackMessage(t))
}

func trackMessage(t Track) Message {
	title, subtitle, body, _ := trackText(t)
	return Message{Title: title, Subtitle: subtitle, Body: body}
}

func (h *Handler) announce(state *State, t Track, msg Message) error {
	state.Generation++
	h.cancelArt(state)
	return h.prepareArt(state, t, msg, state.Generation)
}

// ---------- art ----------

type artPlan struct {
	ready   string  // image path that already exists
	input   string  // ffmpeg input when fetch is true
	output  string  // ffmpeg output path when fetch is true
	none    string  // marker written when a local extraction fails
	timeout float64 // seconds
	fetch   bool
}

func (h *Handler) prepareArt(state *State, t Track, msg Message, generation int64) error {
	if !h.cfg.ArtOn {
		return h.startNotify(state, msg)
	}
	plan, err := h.planArt(t)
	if err != nil {
		h.warnOnce("mac-notify art: " + err.Error() + ", notification continues without art")
		return h.startNotify(state, msg)
	}
	if plan == (artPlan{}) {
		return h.startNotify(state, msg)
	}
	if !plan.fetch {
		msg.Image = plan.ready
		return h.startNotify(state, msg)
	}
	h.ensureArtDir()
	args := []string{"-y", "-i", plan.input}
	if plan.none != "" {
		args = append(args, "-map", "0:v:0")
	}
	args = append(args,
		"-frames:v", "1",
		"-vf", "scale='min(512,iw)':-2",
		"-q:v", "3",
		plan.output,
	)
	id, err := h.execRun("ffmpeg", args, plan.timeout)
	if err != nil {
		// No .none marker on a spawn failure: the next play may succeed.
		h.warnOnce("mac-notify ffmpeg failed: " + err.Error() + ", notification continues without art")
		return h.startNotify(state, msg)
	}
	if state.PendingArt == nil {
		state.PendingArt = make(map[string]*PendingArt)
	}
	state.PendingArt[strconv.FormatInt(id, 10)] = &PendingArt{
		ID:         id,
		Message:    msg,
		Generation: generation,
		Output:     plan.output,
		NonePath:   plan.none,
	}
	return nil
}

func (h *Handler) planArt(t Track) (artPlan, error) {
	if link := strings.TrimSpace(t.AlbumArtURL); link != "" {
		if path, ok := fileURLPath(link); ok {
			if h.exists(path) {
				return artPlan{ready: path}, nil
			}
			h.debugOnce("mac-notify art: cached cover is missing: " + path)
		} else if strings.HasPrefix(link, "data:") {
			if len(link) <= maxDataURL {
				return h.remotePlan(link, link, 4)
			}
			h.debugOnce("mac-notify art: embedded data URL is too large, skipping art")
		} else if strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://") {
			return h.remotePlan(link, link, 4)
		}
	}

	if id := youtubeID(t.Path); id != "" {
		url := "https://i.ytimg.com/vi/" + id + "/hqdefault.jpg"
		return h.remotePlan(url, url, 4)
	}
	if isLocal(t.Path) {
		key := sha256Key(t.Path)
		img := artDir + "/local-" + key + ".jpg"
		none := artDir + "/local-" + key + ".none"
		if h.exists(img) {
			return artPlan{ready: img}, nil
		}
		if h.exists(none) {
			return artPlan{}, nil
		}
		return artPlan{input: t.Path, output: img, none: none, timeout: 10, fetch: true}, nil
	}
	return artPlan{}, nil
}

func (h *Handler) remotePlan(key, input string, timeout float64) (artPlan, error) {
	out := artDir + "/url-" + sha256Key(key) + ".jpg"
	if h.exists(out) {
		return artPlan{ready: out}, nil
	}
	return artPlan{input: input, output: out, timeout: timeout, fetch: true}, nil
}

func (h *Handler) ensureArtDir() {
	if h.mkdirDone {
		return
	}
	h.mkdirDone = true
	if err := h.host.Call("fs.mkdir", map[string]string{"path": artDir}, nil); err != nil {
		h.warnOnce("mac-notify: cannot create art cache: " + err.Error())
	}
}

func (h *Handler) exists(path string) bool {
	var ok bool
	if err := h.host.Call("fs.exists", map[string]string{"path": path}, &ok); err != nil {
		h.debugOnce("mac-notify fs.exists: " + err.Error())
		return false
	}
	return ok
}

func (h *Handler) writeMarker(path string) {
	if err := h.host.Call("fs.write", map[string]string{"path": path, "content": ""}, nil); err != nil {
		h.debugOnce("mac-notify fs.write: " + err.Error())
	}
}

func (h *Handler) cancelArt(state *State) {
	for key, pa := range state.PendingArt {
		if err := h.host.Call("exec.cancel", map[string]any{"id": pa.ID}, nil); err != nil {
			h.debugOnce("mac-notify exec.cancel art: " + err.Error())
		}
		delete(state.PendingArt, key)
	}
}

func sha256Key(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// ---------- notifications ----------

func (h *Handler) startNotify(state *State, msg Message) error {
	return h.tryBackends(state, msg, h.orderedBackends(), 0)
}

func (h *Handler) candidates() []string {
	if h.cfg.Notifier == "osascript" || h.cfg.Notifier == "terminal-notifier" {
		return []string{h.cfg.Notifier}
	}
	return []string{"terminal-notifier", "osascript"}
}

func (h *Handler) orderedBackends() []string {
	c := h.candidates()
	if h.active == "" {
		return c
	}
	for i, name := range c {
		if name == h.active {
			out := append([]string{h.active}, append(append([]string{}, c[:i]...), c[i+1:]...)...)
			return out
		}
	}
	return c
}

func (h *Handler) tryBackends(state *State, msg Message, backends []string, start int) error {
	var errs []string
	for i := start; i < len(backends); i++ {
		name := backends[i]
		id, err := h.execRun(name, h.backendArgs(name, msg), 30)
		if err != nil {
			if h.active == name {
				h.active = ""
			}
			h.debugOnce("mac-notify " + name + ": " + err.Error())
			errs = append(errs, name+": "+err.Error())
			continue
		}
		if h.active != name {
			h.active = name
			h.log("info", "mac-notify using backend: "+name)
		}
		if state.PendingNotify == nil {
			state.PendingNotify = make(map[string]*PendingNotify)
		}
		state.PendingNotify[strconv.FormatInt(id, 10)] = &PendingNotify{
			ID:       id,
			Message:  msg,
			Backends: backends,
			Next:     i + 1,
			Current:  name,
		}
		return nil
	}
	return h.noBackend(state, msg, errs)
}

func (h *Handler) backendArgs(name string, msg Message) []string {
	switch name {
	case "terminal-notifier":
		return terminalNotifierArgs(msg, *h.cfg)
	case "osascript":
		return osascriptArgs(msg, *h.cfg)
	}
	return nil
}

func (h *Handler) noBackend(state *State, msg Message, errs []string) error {
	all := strings.Join(errs, "; ")
	if len(errs) > 0 && allConcurrency(errs) {
		h.debugOnce("mac-notify: exec busy, dropping notification")
		return nil
	}
	if all == "" {
		all = "all notifier backends failed"
	}
	text := "mac-notify: no notifier backend — " + all
	if strings.Contains(text, "allowlist") {
		text += ". Add the binaries to [plugins] allowed_binaries in config.toml"
	}
	h.warnOnce(text)
	body := msg.Body
	if msg.Subtitle != "" {
		body = msg.Subtitle
	}
	if err := h.host.Call("notify", map[string]string{"title": msg.Title, "body": body}, nil); err != nil {
		h.debugOnce("mac-notify notify fallback: " + err.Error())
	}
	return nil
}

func allConcurrency(errs []string) bool {
	for _, err := range errs {
		if !strings.Contains(err, "concurrency") {
			return false
		}
	}
	return true
}

// ---------- host helpers ----------

func (h *Handler) execRun(binary string, args []string, timeout float64) (int64, error) {
	var out struct {
		ID int64 `json:"id"`
	}
	err := h.host.Call("exec.run", struct {
		Binary  string   `json:"binary"`
		Args    []string `json:"args"`
		Timeout float64  `json:"timeout,omitempty"`
	}{Binary: binary, Args: args, Timeout: timeout}, &out)
	if err != nil {
		return 0, err
	}
	if out.ID == 0 {
		return 0, errors.New("exec.run returned no process id")
	}
	return out.ID, nil
}

func (h *Handler) nowMS() int64 {
	var now int64
	if err := h.host.Call("time", struct{}{}, &now); err == nil {
		return now
	}
	return time.Now().UnixMilli()
}

func (h *Handler) recentlyAnnounced(state *State, path string) bool {
	if path == "" || state.LastPath != path {
		return false
	}
	return h.nowMS()-state.LastAtMS < dedupMS
}

func (h *Handler) cancelTimer(state *State) {
	if err := h.host.Call("timer.cancel", map[string]any{"id": timerID}, nil); err != nil {
		h.debugOnce("mac-notify timer.cancel: " + err.Error())
	}
	state.PendingTrack = nil
}

func (h *Handler) loadState() (State, error) {
	if h.memOnly {
		return h.mem, nil
	}
	var state State
	if err := h.host.Call("store.get", map[string]string{"key": storeKey}, &state); err != nil {
		h.memOnly = true
		h.debugOnce("mac-notify store unavailable, keeping state in memory: " + err.Error())
		return h.mem, nil
	}
	return state, nil
}

func (h *Handler) saveState(state State) error {
	if h.memOnly {
		h.mem = state
		return nil
	}
	err := h.host.Call("store.set", struct {
		Key   string `json:"key"`
		Value State  `json:"value"`
	}{Key: storeKey, Value: state}, nil)
	if err != nil {
		h.memOnly = true
		h.mem = state
		h.debugOnce("mac-notify store unavailable, keeping state in memory: " + err.Error())
	}
	return nil
}

func (h *Handler) log(level, msg string) {
	_ = h.host.Call("log", map[string]string{"level": level, "message": msg}, nil)
}

func (h *Handler) logOnce(level, msg string) {
	if h.warned[msg] {
		return
	}
	h.warned[msg] = true
	h.log(level, msg)
}

func (h *Handler) warnOnce(msg string)  { h.logOnce("warn", msg) }
func (h *Handler) debugOnce(msg string) { h.logOnce("debug", msg) }
