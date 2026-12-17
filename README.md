# cliamp-plugin-mac-notify

Now Playing desktop notifications for [cliamp](https://github.com/bjarneo/cliamp) on macOS, implemented as a WebAssembly plugin for cliamp 3.

Sends a notification on every track change and when playback (re)starts after a pause or stop, with the track title, artist, and album — including covers and YouTube thumbnails as the notification image — plus an optional "Playlist finished" notification when the queue runs out. A 2-second debounce coalesces fast skipping into a single notification for the track you settle on (art is fetched only for that track). A 2-second per-path dedup keeps a track change and its matching play-start from producing two cards.

cliamp's built-in `cliamp.notify` uses `notify-send`, which only exists on Linux. This plugin prefers `terminal-notifier` when it is installed and otherwise uses the built-in `osascript`. On Linux it falls back to the host's `notify` call (`notify-send`).

> The Control Center / media-keys "Now Playing" widget is already built into cliamp on macOS (`mediactl`). This plugin adds the desktop notifications.

## Install (cliamp 3)

```sh
cliamp plugins install dbarrerap/cliamp-plugin-mac-notify
```

The installer downloads `mac-notify.wasm` from the repository root and asks you to approve its permissions (`exec`, `fs`, `notify`). Approve it, then restart cliamp.

Manual install: copy `mac-notify.wasm` into `~/.config/cliamp/plugins/`, then approve it:

```sh
cliamp plugins trust mac-notify
```

The plugin ID stays `mac-notify`, so an existing `[plugins.mac-notify]` configuration keeps working. The old Lua file and the Wasm file do not share an approval: approving the Wasm plugin is a new step.

## Configuration

The notifier binaries must be allowlisted. Add to `~/.config/cliamp/config.toml`:

```toml
[plugins]
allowed_binaries = "terminal-notifier, osascript"

[plugins.mac-notify]
# notifier  = "auto"        # auto (default) | terminal-notifier | osascript
# sound     = ""            # macOS sound name, e.g. "Glass"; empty = silent
# group     = "mac-notify"  # terminal-notifier only; "" = stack notifications
# queue_end = false         # true = notify when the queue runs out
# play_start = true         # notify when playback (re)starts (pause/stop -> play)
# debounce  = 2              # seconds to wait after a track change; 0 = off
# art       = "auto"         # auto (default) | on | off; cover + YouTube thumb
```

`ffmpeg` ships in cliamp's default allowlist, so it needs no extra entry. Restart cliamp after editing the config, or use the setup form:

```sh
cliamp setup mac-notify
```

Existing boolean and number values continue to work even though cliamp passes plugin settings to a Wasm plugin as strings.

## terminal-notifier (optional)

```sh
brew install terminal-notifier
```

With the default `notifier = "auto"`, the plugin prefers `terminal-notifier` when it is installed and allowlisted. It gives you:

- a proper app icon instead of the generic **Script Editor** icon,
- `-group`: each new track **replaces** the previous notification instead of stacking in Notification Center,
- `-contentImage`: the cover as the notification thumbnail,
- `-sound` and per-notification control.

Two one-time steps after installing:

1. Allow it in the allowlist (see Configuration above) and restart cliamp.
2. Grant the permission: **System Settings → Notifications → terminal-notifier → Allow Notifications** (style: Banners or Alerts).

Check the state at any time:

```sh
terminal-notifier -diagnose
```

Look for `authorization authorized`. If it says `denied` or `not requested yet`, the app needs to be enabled in System Settings.

## macOS notification permission

`osascript` notifications are attributed to **Script Editor** (generic icon, no image, notifications stack). Enable them once:

**System Settings → Notifications → Script Editor → Allow Notifications**

If a Focus (Do Not Disturb) mode is active, notifications are delayed until it ends.

## Album art

The plugin first uses the `album_art_url` that cliamp includes in track events:

- A `file://` cover (the embedded art of local files, already cached by cliamp) is passed directly to `terminal-notifier`.
- An `https://` or `data:` image is converted to a cached JPEG with `ffmpeg`.
- When `album_art_url` is empty, the plugin keeps the older fallback: YouTube video thumbnails are downloaded from `https://i.ytimg.com/vi/<id>/hqdefault.jpg`, and local files are probed with `ffmpeg` for embedded art.

Derived images are cached in `/tmp/cliamp-mac-notify/`. Local files without embedded artwork are remembered (`.none` marker) and are not re-probed; network failures are **retried on the next play** instead of being cached. The `art` setting (`auto`, `on`, `off`) controls the whole pipeline.

Notes:

- `ffmpeg` ships in cliamp's default allowlist — no extra configuration.
- Other streams and URLs stay text-only.
- `osascript` cannot display images: with that backend the banner stays text-only.
- Disable with `art = "off"` in `[plugins.mac-notify]`.

## Backends

1. `terminal-notifier` — if allowed and installed
2. `osascript` — built into macOS
3. `cliamp.notify` (`notify-send`) — Linux fallback

Failures are logged once with the exact fix (usually the `allowed_binaries` line above). Notification processes are asynchronous, so the plugin stores pending work and falls back only after the previous backend fails.

## Test

From a running cliamp, send a sample notification:

```sh
cliamp plugins call mac-notify test
```

Build and validate the Wasm module without a running player:

```sh
cliamp plugins build .
cliamp plugins check mac-notify.wasm
cliamp plugins test mac-notify.wasm
```

The diagnostic host does not simulate playback events; use real tracks and `cliamp plugins logs mac-notify` to exercise the hooks.

## Debugging

Plugin logs: `~/.config/cliamp/plugins.log` or:

```sh
cliamp plugins logs mac-notify
```

Backend health: `terminal-notifier -diagnose` and `cliamp plugins call mac-notify test`.

## Legacy: cliamp 2.5

`mac-notify.lua` remains in the repository for cliamp 2.5, which still loads Lua plugins. cliamp 3 ignores the Lua file and installs `mac-notify.wasm` instead. The last Lua-only release is tag `v1.5.0`.

```sh
cliamp plugins install dbarrerap/cliamp-plugin-mac-notify@v1.5.0
```

## Development

The plugin is written in Go and uses the ABI 1 SDK generated by `cliamp plugins new --lang go`. Go 1.26 or later and cliamp 3 are required.

```sh
go test ./...
cliamp plugins build .
cliamp plugins dev .
```

`cliamp plugins build .` compiles the Go source for `wasip1` and writes `mac-notify.wasm` to the repository root, next to `plugin.json` and `setup.json`. Commit the built file with each release; the installer downloads `<id>.wasm` from the root.

## License

MIT
