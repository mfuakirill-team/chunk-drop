# ChunkDrop — Usage guide

*The quick start in the [README](../README.md) gets you sending in 5 minutes.
This guide covers everything else: install details, options, what the receiver
needs, troubleshooting. Same doc order, deeper answers.*

The engine is a **single self-contained binary** — no installer, no runtime
dependencies, no assets next to it. Copy it anywhere and run it. Config and
keys live in your home directory (paths below).

---

## 1. Install (per sending machine)

You need the binary for the sending machine's OS:

- **Windows 10/11 x64** → `chunkdrop-windows-amd64.exe`
- **Linux x64** → `chunkdrop-linux-amd64`
- **Linux ARM64** (Raspberry Pi, NAS) → `chunkdrop-linux-arm64`

### Build from this checkout (any machine)

Requirements (only for building, never for running):

- Go 1.27+
- Node.js 20.19+ (`npm`)

```bash
make engine-win       # → bin/chunkdrop-windows-amd64.exe
make engine-linux     # → bin/chunkdrop-linux-amd64 + bin/chunkdrop-linux-arm64
make engine-mac       # → bin/chunkdrop-darwin-arm64 (untested, community)
```

Prefer a plain build for *this* machine? `make engine` → `bin/chunkdrop`.
The web app is compiled in (`go:embed`); **the binary has no external files**.

### Or copy an existing binary

Windows ↔ Linux builds cross-compile from anywhere: build once on your dev
box, ship `bin/` contents to the others (USB stick, scp, whatever).

### Windows unboxing

1. Double-click `chunkdrop-windows-amd64.exe` (or run from PowerShell).
2. **SmartScreen** may show "Windows protected your PC" → **More info** →
   **Run anyway** (unverified publisher, no code-signing cert — accepted
   risk, `docs/PLAN.md` §5). This appears once per machine.
3. **Firewall prompt** (first run): allow on **private networks** — that's
   your LAN. Do **not** tick "public networks".

A console window opens — that's the engine. Keep it open while sending.

---

## 2. Configure (once per machine)

The engine stores its config in your home directory:

| OS | Config file |
|---|---|
| Linux/macOS | `~/.config/chunkdrop/engine.toml` |
| Windows | `%APPDATA%\chunkdrop\engine.toml` (Explorer paste works) |

The same directory also holds `engine.log` (always-on rotating log, §3).
First run creates the file as a template and tells you so. On a fresh
install the hub is **already configured** (`hub_url`/`stun_url` point at
the default hub), so the internet mesh is on out of the box — the only
line you ever need to change is the group key, and you can do that from
the dashboard (§2.1) without touching the file at all.

### 2.1 Group key

The **group key** is the shared secret of your group. It authorizes the
*sender side* — creating a transfer session from picked paths. Receivers
(phone) never need it; they get per-transfer keys via the QR code.

**Set it in the dashboard** (the normal way): type the key into the
"group key" field of the sender dashboard. It is **applied instantly** —
the mesh rekeys on the spot, no restart — and `engine.toml` is updated
~20 s later, so a quick correction within that window is written only
once. Any key value works (there is no length or character-format
requirement beyond what TOML and HTTP headers can physically carry:
no quotes, backslash or control characters). **No old key is needed —
ever.** The engine trusts the dashboard's own stamp (custom header +
Origin), not a previously typed key, so a browser that lost its saved
copy (hand-edited toml, wiped PWA storage, a different browser) just
types the key again; re-typing the key that is already set is a harmless
no-op.

```bash
# Linux / macOS — the keygen alternative
./engine keygen                       # prints e.g. "b3f9…-style 43-char key"
nano ~/.config/chunkdrop/engine.toml  # set: group_key = "<paste output>"
```

```powershell
# Windows
.\chunkdrop-windows-amd64.exe keygen     # prints a fresh key
notepad %APPDATA%\chunkdrop\engine.toml
```

**Where does the key show up?** In the web dashboard (sender side) you'll
paste it once per browser; the browser remembers it in `localStorage`.
Phone receivers never type it.

**Rotation** (`docs/SECURITY.md` §7): when someone leaves the group, set
a new key (dashboard or `engine keygen`) and hand it to the machines you
trust — every engine applies the change live; devices still holding the
old key drop off until they get the new one.

### 2.2 Optional settings

Edit `engine.toml`; restart the engine after changes.

| Key | Default | Meaning |
|---|---|---|
| `port` | `8090` | TCP port the server binds. |
| `log_level` | `info` | Persisted log verbosity: `debug`, `info`, `warn` or `error`. The desktop control window's **Debug mode** checkbox flips it live and saves it here (no restart); `--debug`/`--log-level` override it for that run. |
| `bind_ip` | *(auto)* | LAN address to advertise in QR links. Only set it if auto-detect picks the wrong adapter (see §5.4 — auto-detect prefers the adapter with the default route and demotes virtual/VPN adapters). On a Direct-link-capable host (Linux/Windows) leaving this empty binds all interfaces so the runtime P2P interface is reachable; pinning an IP overrides that and limits Direct link to that address. |
| `hub_url` | `wss://drop.404.mn/hub/ws` (fresh installs) | Hub websocket endpoint. Empty (explicitly set in an older config) = internet mesh off: LAN-only, M0/M1 behavior. |
| `stun_url` | `stun:drop.404.mn:3478` (fresh installs) | STUN server for WebRTC NAT traversal. Empty is fine on a plain LAN. |
| `mesh_mode` | `auto` | Global mesh mode (§4.2.1): `auto` (LAN + internet), `local` (LAN only, hub off) or `internet` (hub only). The dashboard's Mesh mode card writes this; hand-editing works too. |
| `hub_channel` | `auto` | Hub connection channel (M3): `auto` = plain `wss` first, and on dial/verification failure fall back to **inner TLS over `ws://`** (for networks whose proxy intercepts the outer TLS handshake); `tls` = wss only; `ws-tls` = inner-TLS only. `GET /api/hub` shows the channel in use. |
| `hub_cert_pin` | *(empty)* | Optional SPKI pin of the hub's TLS certificate, `sha256/<base64>` (comma-separated list allowed for key rotation; `make pin HOST=drop.404.mn` prints the current value). Enforced **in addition to** normal chain verification: a proxy whose root CA is trusted by your OS can no longer silently read hub traffic — the connection aborts loudly instead. On MITM networks this pins the inner-TLS channel to the genuine hub key. |
| `hub_ws_url` | *(derived)* | Override for the `ws://` endpoint the inner-TLS channel dials. Empty = derived from `hub_url` (same host and path, `ws://`, port 443 dropped). Only needed when the port-80 endpoint lives on a nonstandard port/path. |
| `wifi_direct` | `auto` | **Direct link** (engine↔engine WiFi Direct): `auto` = on — the engine probes whether the Wi-Fi driver can run a P2P link *next to* your normal WiFi; a host that can't reports `unsupported` and the radio is never touched, so your WiFi can never be broken by it. `off` = feature disabled entirely. The dashboard's Direct link card writes this; `--wifi-direct auto\|off` overrides on the command line. Phones/macOS cannot join a Direct link — they always use the normal WiFi/hub mesh. |
| `allow_remote_dashboard` | `false` | Dashboard/control access from **other devices**. Off: the dashboard works only on the engine machine itself (loopback or its own LAN address); other devices get a 404 even with the group key. Turn on only for headless engines (e.g. a NAS whose dashboard you open from a laptop). Receiving links always work from other devices regardless. |
| `receive_dir` | *(M1)* | Where received uploads land (upload direction ships in M1). |
| `max_upload_bytes` | `106253862144` | Per-transfer upload cap (M1). Ignore for now. |

### 2.3 Delete everything

Nothing is written outside the config file (sessions are RAM-only, files
stream straight from disk). To uninstall: delete the binary and the config
directory.

---

## 3. Run the engine

```bash
./engine                     # port from config (default 8090)
./engine --port 8091         # one-off port override
./engine --bind 192.168.1.20 # pin the advertised LAN IP (see §5.4)
./engine --no-browser        # do not auto-open the dashboard on start
./engine --wifi-direct off   # one-off Direct-link off (config wins otherwise)
./engine --gui               # force the tray + control window (desktop required)
./engine --no-gui            # headless: no tray, no control window (old behavior)
./engine --debug             # verbose logs: every request, chunk, step
./engine --log-level warn    # quiet: info hidden (debug|info|warn|error)
./engine help                # all flags + the file paths of THIS setup
./engine version
./engine keygen              # fresh group key (see §2.1)
```

`engine help` prints the exact paths for the current setup — config,
device key and the default receive folder — so you never have to guess
where files live. At startup the engine logs the same: the config line
(`config: …`) appears right after `sync folder: …`.

**Log levels** (`--log-level`, or `--debug` as shorthand for `debug`):

| Level    | Shows                                                                    |
|----------|--------------------------------------------------------------------------|
| `debug`  | everything — every HTTP request (method/path/status/duration), every stored chunk, every auth decision |
| `info`   | the default — transfer milestones: slot minted/started/restarted/finished, files landed, sync events |
| `warn`   | info + recovered problems: rejected chunks, wrong keys (401), finish refusals (400), restarts |
| `error`  | failures only — panics, staging errors, 5xx responses                    |

Lines look like `engine: [warn] upload: slot <id> restarted by the phone: state reset, staging wiped`.
**When something misbehaves, run `./engine --debug` and retry** — every step
and every error reason ends up on stderr.

**Log file** (all modes, every platform): the engine always appends the same
lines to `engine.log` next to `engine.toml` (`~/.config/chunkdrop/engine.log`,
`%APPDATA%\chunkdrop\engine.log`). File and desktop-window lines carry a
`YYYY-MM-DD HH:MM:SS` timestamp prefix; stderr keeps the terminal format
above. Rotation is automatic: 1 MiB per file × 3 files (`engine.log`,
`engine.log.1`, `engine.log.2`), so it can never fill the disk. A double-click
Windows launch has no console — this file (and the control window's log pane)
is where its output lives.

Startup output:

```
engine: LAN address: 192.168.16.2 (eth0) — auto-picked

  ChunkDrop engine ready
  dashboard:  http://192.168.16.2:8090/
  receive:    http://192.168.16.2:8090/r/#k=<session-key>
```

Two URLs:

- **`dashboard:`** — open this on the **sending machine** in a desktop
  browser. This is where you pick files and see receiver progress.
- **`receive:`** — what the QR encodes. Don't type it; scan it (or copy
  the link). `<session-key>` is a per-transfer secret.

The engine serves the web app itself (embedded at build time) — **no
Node, no web server needed on the receiving or sending machine.**

What the engine does while running:

- Binds the LAN address it auto-detected (or `bind_ip`/`-bind`). On a Direct-link-capable host (Linux/Windows) with no pinned IP it binds all interfaces instead, so the P2P group interface that appears at runtime is reachable and the dashboard Direct link toggle works without a restart.
- Sessions live **only in RAM** — reboot/close loses them (nothing
  corrupts; just restart the transfer).
- Sessions expire after **24 h**.
- `Ctrl+C` (or window close) = clean shutdown, cancels sessions.

### 3.1 The engine runs as a plain binary

The engine is a single static binary — no Docker needed on the devices
that hold files. Run it directly (§3) on Windows/Linux/macOS; it
auto-detects the LAN, serves the dashboard on 8090/tcp and answers LAN
discovery beacons on 8091/udp.

The only Docker deployment in this repo is the **VPS hub** (a different
program: presence + WebRTC signaling, no LAN, no files) — see
`docs/DEPLOY-VPS.md`.

### 3.2 Desktop tray and control window (Windows, Linux, macOS)

The engine has a small desktop surface: a **tray icon** (StatusNotifierItem
on Linux; the notification area on Windows; menu-bar icon on macOS) and an
**Engine control window** rendered with the same dark-header layout on all
three platforms. It is a control surface only — the transfer dashboard
still lives in your browser.

How it starts:

| Launch | Result |
|---|---|
| **Double-click** the Windows exe (or a Linux/macOS file-manager launch) | Tray/menu-bar icon + control window; the short-lived console window is hidden on Windows; the web dashboard opens in the default browser unless `--no-browser`. If no tray host is available the window opens directly. |
| **From a terminal** (`cmd`, PowerShell, `./chunkdrop`) | Tray/menu-bar icon + browser dashboard (unless `--no-browser`); no control window at startup. The console stays attached — wait/exit/`Ctrl+C` are unchanged. |
| `--gui` | Force tray + control window (clear error when there is no desktop session). |
| `--no-gui` | Disable tray and window — the historical headless behavior. |
| SSH / no display / no session bus (Linux), SSH session (macOS), other platforms | Unchanged headless/terminal behavior automatically. |

The control window shows:

- **Dashboard address** — **Open** (default browser) and **Copy** (clipboard).
- **Sync folder** — **Open**.
- **Config file** — **Open** (config folder).
- **Debug mode (verbose logs)** — applies **immediately without restarting**
  the engine: active transfers and an existing Direct link survive. Toggling
  it calls the live logger and saves `log_level = "debug"|"info"` to
  `engine.toml`. `--debug`/`--log-level` still take precedence for that run's
  startup.
- **Show logs / Hide logs** — collapsed by default; expands the window with
  the last live log lines (same lines as the terminal, timestamped, with the
  log-file path next to it). The window auto-sizes its height to the content,
  can be resized horizontally (controls wrap on narrow widths), and the log
  pane expands to fill extra height.
- **SHARE EXE WITH KEY** (Windows + Linux + macOS) — opens a save dialog and
  writes a copy of the running executable named
  `chunk-drop-SHARE-<group-key>[.exe]` (using the device's current group
  key). Give that file to another person: when they run it, it writes the
  group key into their config on first init and offers to rename itself to
  the normal platform name (`chunkdrop-windows-amd64.exe` /
  `chunkdrop-linux-amd64` / `chunkdrop-darwin-arm64`). On Linux the dialog
  uses `zenity`/`kdialog` when available; on macOS it uses the native file
  panel through `osascript`; either falls back to `~/Downloads`.
- The header shows the current **Direct link** state; action feedback
  (copied, opened, errors) appears briefly as a toast.

The **X** button (red close button on macOS) hides the window to the tray /
menu-bar icon (the engine keeps running); use the icon to reopen it. Quit
from the tray menu (**Quit**) or press `Ctrl+C` in the terminal. Tray menu:
**Open window**, **Open dashboard**, **Open sync folder**, **Open config
folder**, **Quit**; its tooltip is the dashboard URL, and clicking the icon
opens/focuses the window (on macOS the menu-bar icon opens this menu).

Starting the engine a second time while the desktop surface is already
running does not start a second engine: it focuses/opens the existing
window and exits cleanly (`--no-gui` keeps the old multi-instance behavior).
Linux GUI is tested against Cinnamon/X11 (XWayland also works); Windows 10/11
is the other primary target. macOS has the same control window and menu-bar
surface (AppKit helper process; Apple Silicon build); Direct link there
remains `unsupported`.

---

## 4. Send → receive walkthrough

### 4.1 On the sending machine

1. Open the **dashboard** URL from the startup banner in a desktop browser.
   (Chrome/Edge/Firefox — any modern one.)
2. **Pick files…** (multi-select) or **Pick folder…** (recursive walk).
   - Selected paths appear in their own **frame** (blue border) with a
     **Reset** button — obvious what's about to be sent.
   - "pack files as ZIP" is optional; for folders it can be handy on
     phones (one file to save instead of a tree). It's a ZIP with
     **no compression** (store mode) — near-instant pack.
3. **Start transfer** → the engine hashes chunks on the fly (SHA-256 per
   4 MiB chunk) → a **QR code** appears. **Cancel** (right of Start)
   ends the session.
4. Below the QR: **Copy link** (fallback). Live receiver progress moved
   to the **Clients / Activity** panel on the right (§4.1.1).

### 4.2 On the receiving device

Requirements: a **browser**, on the **same network** (same Wi-Fi/LAN
subnet). Nothing installed, no account, no app.

1. Scan the QR with the phone camera (or open the copied link on any
   device — desktops included). Without the QR: paste the session key
   or a `/r/#k=…` link into the form at the bottom of the sender
   dashboard and press **Receive**.
2. The page shows the file list: paths, sizes, chunk counts. Verify what
   you're about to save matches what you expected.
3. Tap **Save all…**
   - Phone asks *where* to save (iOS: Files app location; Android:
     Downloads or a folder you pick) — confirm once.
   - Files stream chunk-by-chunk, each chunk SHA-256-verified; network
     hiccups are retried patiently (20 s patience window) instead of
     killing the transfer.
4. Per-file ✓ marks appear live; a detailed transfer **log** sits in a
   collapsible card below the file list. Sender sees the same progress.
5. Done → "Done — files saved." Open the Files app / Downloads folder.

**Receiving on the sending machine itself** ("Open on this device"
button): works, but saving needs a desktop browser with the File System
Access API (Chrome/Edge/Chromium on Windows/Linux).

### 4.2.1 The Mesh mode + Clients + Activity frames (sender side)
The **Mesh mode** card (M2 step ④) sits above the Clients card: three
big buttons — **Auto / Local / Internet** — one switch for the whole
device. It decides how THIS engine interacts with ALL clients:

- **Auto** — everything: LAN clients direct, internet clients via the
  hub (device-to-device tunnel first, hub relay when hole-punching
  fails).
- **Local** — the local network only. The hub connection is dropped
  entirely (no presence, no internet clients).
- **Internet** — the global internet only. LAN-discovered clients are
  skipped; the hub routes carry everything.

The engine applies the switch instantly (the mesh rebuilds, no
restart) and remembers it in `engine.toml` — it survives a restart.

The **Clients** card lists who is connected, joined by the persistent
device ID (LAN beacons and hub presence carry the same ID):

- **LAN clients** show their IP in the `ip/id` column.
- **🌐** marks a client that is reachable over the internet via the
  hub (or only via the hub).
- **Internet-only clients** have no LAN address — the `ip/id` column
  shows the first characters of their device ID (hover for the full
  ID); their `port` is blank.
- **▼ down** — bytes/s this engine is pulling FROM that client (sync
  folder transfers, verified chunks).
- **▲ up** — bytes/s this engine is serving TO that client.
- Both are live 5 s averages, refreshed every 3 s; "–" means idle
  (no transfer right now), not zero speed.

Below it sits its own **Activity** card showing:

- **Activity** — a concise feed of what's happening: ▲ uploading
  (sessions started, receiver progress), ▼ downloading (sync folder
  pulls from other engines), • info, ! errors. Newest on top, last 12
  lines, refreshed every 3 s.
- **Live receiver progress** of your running transfer (which files the
  phone already has) — moved here from the sender card (M0.2).
- **File names while in flight**: the ▲ line lists which files the
  receiver is pulling right now, and each ▼ phone-push line lists the
  incoming file name(s) (`▼ phone pushing 2 file(s) — a.jpg, b.jpg +
  1 more — 2.1 GiB / 3.9 GiB`) — so you can verify the right files are
  moving, not just the byte count. When a phone batch completes, the
  line settles into `✓ phone sent N file(s) — … — batch done, link
  still open` (the QR stays valid for "Send more").

Both panels are views — the mode switch lives above them, and nothing
here changes a running transfer.

### 4.3 Cancel / stop / close mid-transfer

- Receiver: **Cancel transfer** → session ends, sender sees it. Nothing
  corrupts on the phone (partial files are discarded).
- Sender: **Cancel** (next to **Start transfer**) ends the current
  session immediately — same effect as the receiver cancelling.
- Sender: closing the dashboard tab is fine (chunks are served by the
  engine, not the tab). To end everything, `Ctrl+C` the engine.
- **Resume-after-close** (closing the phone tab mid-transfer, reopening
  the same link) is deliberately **M3** — in M0 the receiver restarts the
  *chunks*, not from scratch: it skips nothing (fresh session), so a
  full re-download happens. Design decision, not a bug; see
  `docs/PLAN.md` §3.

### 4.4 Chunk math (why it's robust)

Files travel as 4 MiB chunks (1024/2^22 bytes), each SHA-256-verified
individually by the receiver and retried with backoff. A 4 GB file =
~1024 chunks; a 5-second Wi-Fi dropout costs one 4 MiB re-request, not a
restart. The `X-Chunk-Hash` response header is a cross-check: the
receiver hashes the bytes itself and compares both.

### 4.5 Receive from a phone (phone → PC push, M1)

The reverse direction: the phone pushes files **into** the PC.

1. On the dashboard click **Open a phone upload link** (the *Receive
   from a phone* card). A QR appears.
2. Scan it (or copy the link) with the phone — it opens the `/u/`
   page. Pick **Choose files** or **Choose a folder**.
3. The phone builds the manifest (hashes every 4 MiB chunk), streams
   the chunks, and the engine verifies **every** chunk server-side
   before keeping it. The phone shows **which file is being sent**,
   and the dashboard's ▼ line lists the incoming name(s) — verify on
   either screen that the right files are moving.
4. Done — the files land in the **sync folder**
   (`~/Downloads/chunk-drop-files`) and propagate to your other
   engines automatically. (Set `receive_dir` in engine.toml to keep
   uploads on this PC instead.)

Notes:

- The link is dangerous-ish while open: **anyone with it can upload**
  to this PC until you press **Close link** (or it expires, 24 h).
  Close it as soon as the phone is done — closing is instant and
  terminal: the phone's next chunk/start gets a 401, and the card
  never re-opens a link you closed (you press the button again for
  the next transfer).
- One link, several batches: the phone's **Send more** starts a fresh
  batch on the same QR (the dashboard keeps showing it — the card only
  re-mints if the link ends on its own, e.g. expired or engine
  restarted). **Close link** kills the key instantly for every
  purpose: no start, chunk, or finish goes through afterwards.
- Upload sessions are RAM-only: restarting the engine kills a
  half-finished upload (the phone page shows an error; start a new
  link).
- Phone mtimes are preserved, so mesh newest-wins and sorting stay
  meaningful.

---

## 4.9 Install as an app (PWA) on the phone

The receiver page is an installable **PWA** (Add to Home Screen) — an
icon on the phone's home screen that opens ChunkDrop full-screen, like
a native app. Nothing is downloaded from an app store; the phone
fetches the app from the engine the first time.

> **The 404 note:** a `404` on `/api/peers` from a phone is **normal**
> — the dashboard is local-only by default (SECURITY.md §2), so other
> devices get the generic `404` there even with the group key. Phones
> use the receive page (`/r/` QR links) and never need the dashboard;
> the receive link shows no "back to sender dashboard" button for that
> reason. Receiving is unaffected, and so are the public static assets
> (`/assets/*`, `/icons/*`). A `404` on a *receive* page means an old
> engine binary: rebuild/redeploy (`make engine` /
> `docker compose up -d --build`).

### Android (Chrome, Chromium, Firefox)

1. Phone on the **same Wi-Fi** as the engine; open the engine URL
   (`http://<engine-ip>:8090/`) — any page of it works (dashboard or
   a receive link).
2. Menu **⋮ → Add to Home screen / Install app** → confirm.
   - Chrome shows a native install banner on second visit.
3. The icon (blue chunk-arrow) appears with the app name — launch
   opens it standalone, no browser bars.

### iOS/iPadOS (Safari — required for installs)

1. Open the engine URL in **Safari** (PWA install only works from
   Safari; the page itself runs fine in any browser).
2. **Share button → Add to Home Screen → Add**.
3. Launch from the home screen — standalone, full screen.

### What the installed app does

- Opens the dashboard (or last page) at engine quality — manifest
  view, chunked download with SHA-256 verify, retries.
- **No offline mode**: it's a LAN tool; without the engine reachable
  it shows the connection error. (Caching/offline is not a goal — see
  `docs/PLAN.md`.)
- Update = reload the page; the engine always serves the newest
  embedded build.

### PWA tech notes (for the curious)

- Manifest: `web/public/manifest.webmanifest` — name, standalone
  display, 192/512 PNG icons + maskable variants, `theme_color`.
- Icons: generated by `go run ./scripts/genicons` → `web/public/icons/`
  (reproducible, no binary assets in git).
- **No service worker (deliberate)**: install prompts work without one
  on Android Chrome and iOS Safari; a SW would add offline caching
  complexity that fights the "engine is the source of truth" model.
  If install prompts misbehave on some Chromium build later, a
  minimal cache-first-on-static SW is the fallback plan.

### 5.0 "404" on `/api/peers` (or any dashboard API) from a device

First check: **are you on another device?** The dashboard/control
surface is local-only by default (the dashboard can point a session at
any path and open dialogs on the engine PC — a remote control surface
is an attack vector). Another device gets the generic `404` even with
the correct group key, and that includes `/api/peers`, `/api/activity`,
`/api/start`, `/api/pick/*`, and the dashboard at `/`. Receiving (`/r/`
links) is unaffected — the page and its static bundle (`/assets/*`,
`/icons/*`) stay public, only the dashboard entry is guarded. If you
really need the dashboard from another device (headless NAS), set
`allow_remote_dashboard = true` in `engine.toml` and restart — it stays
group-key gated.

Otherwise: you're talking to an **old engine binary**. All dashboard
routes shipped in M0.1–M0.2; a `404` there means the route doesn't
exist. A wrong *key* answers `401`, never `404`. Fix: rebuild and
restart the engine, and hard-refresh the page (`Ctrl+Shift+R`) to drop
the cached old web app.

### 5.1 "Receiver's browser says it can't reach / connection refused"

- Are both devices on the **same network**? Guest Wi-Fi isolation and
  "AP isolation" on routers block device-to-device traffic — this is the
  #1 cause. Try the sender's URL in the *receiver's* browser: if it
  doesn't load, it's network, not ChunkDrop.
- **Firewall on the sender**: first Windows run shows the allow prompt
  (see §1). Linux: `sudo ufw allow 8090/tcp` (or your distro's tool);
  `firewalld`: `sudo firewall-cmd --add-port=8090/tcp`.

### 5.2 "401 / group key rejected" (sender dashboard)

- The dashboard's saved key doesn't match `engine.toml` (hand-edited
  file, wiped browser storage, different browser). Just **type the
  current key into the group-key field** — no old key is needed, the
  engine applies it and the dashboard recovers on the next poll (§2.1).
- **First-run template**: if the config still says
  `group_key = "<paste … here>"`, the engine correctly refuses to
  start sessions (fail closed). Set a real key (§2.1).

### 5.3 "Session key rejected (401)" (receiver page)

The QR/session is gone: session expired (24 h), sender pressed
`Ctrl+C`, or receiver hit **Cancel**. Ask the sender for a fresh QR —
that's the whole recovery procedure.

### 5.4 QR points at the wrong IP (VPN / Docker / virtual adapters)

The engine auto-picks a LAN IPv4, but VPNs (WireGuard, OpenVPN, corporate)
create adapters that look like LAN. Symptoms: QR contains an IP the phone
can't reach (e.g. `10.x` VPN range), while both devices are on Wi-Fi.

```bash
./engine --bind 192.168.1.20       # the actual Wi-Fi IP
# or persistent, in engine.toml:   bind_ip = "192.168.1.20"
```

The CLI prompt also offers a numbered picker when several adapters exist.

### 5.5 "Pick folder…" does nothing on the sending machine

`showDirectoryPicker()` needs a secure context and Chromium. On Firefox
the page falls back to multi-file pick — pick the files instead, or run
the dashboard in Chrome/Edge. (Folder receive-saves have the same
caveat, §4.2.)

### 5.6 Where did my file save on the phone?

- **iOS Safari**: the Files app opens a location picker; look in
  **On My iPhone** or the folder you picked, not Downloads.
- **Android Chrome**: the default is **Downloads** (or the folder the
  picker offered).

### 5.7 Windows: double-click shows no console / engine seems gone

A double-click launch is supposed to hide its console and live in the tray +
control window (§3.2). Look for the ChunkDrop tray icon (click it to reopen
the window), and read `%APPDATA%\chunkdrop\engine.log` or the window's
**Show logs** pane for output and any startup error. To watch startup output
live instead, run from PowerShell (`cd` to the folder,
`.\chunkdrop-windows-amd64.exe`) or pass `--no-gui`. SmartScreen refusals close
the window silently — run via right-click → **Run anyway** once.

### 5.8 Restart / resume behavior — quick table

| Event | What happens |
|---|---|
| Wi-Fi blip / 5 s airplane-mode mid-transfer | Chunk retries patiently: network failures keep retrying for **20 s** (backoff up to 4 s per pause) — the phone waits out the blackout and resumes where it stopped. Engine answers (400/401) are final after 3 tries. |
| Phone gave up anyway (network lost > 20 s) | The transfer is **not** marked done; the phone shows the real error. Pick the files again on the phone — the same link restarts cleanly (slot state resets, staging wiped, everything re-uploads). |
| Close receiver tab mid-transfer | In M0: transfer stops. Reopen link → session gone → fresh transfer. (Resume is M3.) |
| `Ctrl+C` engine | Sessions die (RAM-only). Restart → new QR. |
| Engine machine reboot | Same as `Ctrl+C`. |
| 24 h since session start | Session expires → 401/410 → fresh QR. |

### 5.9 Stray "*.part" files in the sync folder (older build)

Engines built before this fix briefly announced their in-progress sync
pulls (`debian.iso.part`), so a peer could pull the half-finished file
back — sometimes repeatedly, as it grew. Fixed: temp files now live in
the excluded `hashes/tmp/` folder and are invisible to sync everywhere
(scan, announcements, planning). Any leftover `*.part` files still
sitting in `chunk-drop-files/` from the old build are plain junk — the
engine ignores them; delete them by hand whenever you like.

### 5.10 "I deleted it, and it came back"

Deleting a file in the sync folder removes it on **every** engine.
This is an explicit signal, not a guess: the engine records the
deletion (file name + mtime of the deleted version) in
`hashes/cache.json` and broadcasts it in every announcement. Peers
delete their copy right away (within one 5 s sync round) and re-announce
the record, so a device that was **offline** during the deletion still
receives it when it returns — records are kept and replayed for 24 h
(`TombstoneTTL`) and survive engine restarts.

Name + mtime decide identity: the same name with the same or an older
mtime is the deleted version (removed); a **newer** mtime is a new file
(kept, synced, stale record dropped). Older builds inferred deletions
from a file merely *not* being announced — which is also what a peer
restarting looks like — so deletions ping-ponged and never converged.
Update all engines; a mixed mesh with old builds can still resurrect
files.

### 5.11 Phone upload problems (M1)

| Symptom | Cause / fix |
|---|---|
| "Open a phone upload link" is greyed out | Set the group key in the dashboard first (the link is minted by the engine, which needs the key). |
| Phone says the computer rejected the transfer | The engine validates names/paths (`docs/PROTOCOL.md` §8) and size caps — rename the file (no `../`, no Windows-reserved names) or raise `max_upload_bytes`. |
| "not enough disk space: need X, Y free, Z reserved → A available" | The batch wouldn't fit the destination **directory's own filesystem** once other transfers in flight are counted. Free up space (or move `receive_dir` to a bigger drive in `engine.toml`) and send again — nothing was written, the phone just retries. The dashboard's Activity feed logs the same numbers. Mesh pulls refuse
the same way — the pull is retried next sync round, so free up space
and it lands then. |
| "Session key rejected"/401 on the phone after it worked | The link was closed (or the engine restarted — upload state is RAM-only). Open a new link. |
| "Send more" after a finished transfer | Works — the same link takes another batch (each batch re-uploads from scratch; staged bytes are re-verified by finish, so nothing stale can land). If the phone reports 401 instead, the link was closed, expired, or the engine restarted — rescan the QR. |
| Dashboard QR dead / re-scanning gives errors | The card keeps the QR while the link lives — through any number of batches. It **mints a fresh one automatically** only when the link ends on its own (24 h expiry, engine restart) or you closed it (closing is terminal; press the mint button for a new link). |
| Phone says "upload incomplete — N of M files abandoned" | The network dropped longer than the 20 s patience window. Stay connected and pick the files again; with `--debug` the engine log shows exactly which chunk failed and why. |
| Photos land with "created today" | The **modified** date is the photo's original date (that's what file managers and photo tools sort/show by default). On Windows the **created** date is stamped correctly too; on Linux/macOS filesystems there is no API to set a file's birth time, so that column stays "now" — a platform limitation, not a transfer bug. |
| Files didn't arrive but the phone says "Sent" | Check the destination: the **sync folder** by default, or `receive_dir` if set. The dashboard's Activity feed logs every landed file. |
| Phone picks a folder but files arrive flat | Firefox (some versions) ignores folder picks — it sends files without their folder prefix. Use Chrome/Safari on the phone, or accept the flat batch. |
| A `hashes/uploads/` folder in the sync folder | That's upload staging — never synced, never announced, auto-cleared. Leave it. |

### 5.12 Internet sync (M2) — how the hub fits in

When two engines share a group key and the configured hub
(`hub_url`), they find each other over the internet and sync with the
same behavior as on the LAN. Under the hood the engine always tries
the **WebRTC tunnel first** (direct device-to-device; the hub sees
nothing of the traffic). If hole-punching fails (symmetric NAT,
blocked UDP), transfers fall back to the **hub relay** — the same
traffic piped through the hub's own websocket, capped near
80 Mbit/s. Both paths speak the identical mesh protocol; nothing to
configure.

| Symptom | Cause / fix |
|---|---|
| Peer visible in the peers panel but sync stalls | `--debug` shows `tunnel`/`relay` lines: `relay takes over` means the tunnel could not connect and the hub relay is carrying the traffic (slow but working). |
| Want to test whether the relay path works | Run the engine with `CHUNKDROP_RELAY_ONLY=1` — it skips the tunnel entirely; if sync works then, the hub path is fine and the NAT/tunnel is the problem. |
| Peer visible but not syncing at all | Check the Clients card's **mode** column: `⏸ off` pauses sync with that peer in both directions. Set it back to `auto`. Toggles reset on restart. |
| Relay transfers are slow | Expected: everything goes through the VPS (~80 Mbit/s ceiling at a 50 ms RTT, shared with signaling). It is a fallback, not the default route. |

### 5.13 `x509: certificate signed by unknown authority` on the hub connection

The engine's log shows repeated `hub connection lost: … x509: …`. This
means **your network is intercepting TLS** (a corporate/hotel/campus
proxy terminating `:443` with its own certificate). The engine refuses
it — correctly: that proxy could read everything to and from the hub.

Note the URL in the error: hub websocket dials **never follow HTTP
redirects** (a redirect could retarget the hub connection, and on
intercepting networks the followed request dies with a misleading x509
error instead of the truth). If you see a `30x`/`got status` error on a
`ws://` dial, whatever answered `:80` on your network — a captive
portal or corporate proxy, not the hub — is the problem; a VPN or a
network without interception is the fix, not a config change.

Options, in order of preference:

1. **Nothing to do (M3 default).** If the hub runs with the inner-TLS
   channel enabled (VPS side, see `docs/DEPLOY-VPS.md`), `hub_channel`
   = `auto` (the default) already falls back to **real TLS inside a
   plaintext `ws://` connection** — the proxy's fake handshake never
   happens and the genuine hub certificate is verified inside the
   tunnel. `GET /api/hub` shows `"channel": "ws-tls"` when it is in
   use. If the port-80 `ws://` endpoint is blocked too, both channels
   fail — that is an outage, loudly reported, never a silent reading
   proxy.
2. **A SOCKS/HTTPS proxy you control.** The engine honors
   `HTTPS_PROXY`/`NO_PROXY` for the hub connection (Go stdlib proxy
   rules):
   `HTTPS_PROXY=socks5://127.0.0.1:9050 NO_PROXY=localhost,127.0.0.1,192.168.0.0/16 ./engine`.
   Note: static Go binaries ignore `proxychains`-style injection
   (no dynamic linker hooks) — environment variables are the way.
3. **Pin the hub certificate** (`hub_cert_pin`, or the pin baked in at
   build time — shipped builds carry the hub's leaf-key pin by default,
   so nothing needs to be written into `engine.toml` unless you build
   yourself or rotate keys). The pin does not restore connectivity on a
   full-MITM network, but it guarantees that a network whose proxy CA
   *is* trusted by your OS cannot silently read the hub connection —
   the mismatch aborts loudly.

Diagnostic aid: `CHUNKDROP_RELAY_ONLY=1` is unrelated to TLS but handy
next to the above — it pins the transfer path to the hub relay so you
can tell "hub reachable, tunnel broken" apart from "hub unreachable".

---

## 6. Direct link (engine ↔ engine over WiFi Direct)

For the case the LAN mesh can't cover: **two engines on DIFFERENT WiFi
networks** (your laptop on the café WiFi, your desktop on the home WiFi;
or a phone-hotspot laptop) that are in radio range of each other. Direct
link forms a peer-to-peer Wi-Fi link *next to* each machine's normal
WiFi — nobody switches networks, nothing re-connects, and the sync mesh
(discovery beacons, chunk pulls) flows over the new interface
automatically.

- **Engine ↔ engine only.** WiFi Direct has no browser/phone-side
  story — iPhone and macOS cannot join. Phones and Macs keep using the
  normal WiFi/hub mesh.
- **Fully offline.** The rendezvous (finding the peer, deciding roles,
  pairing) never touches the hub or the internet — two engines in a
  bunker link up.
- **Persistent.** Once up, the link stays while both engines run.
- **Trust unchanged.** Pairing (WPS push-button) is transport, not
  trust — every request over the link still carries `X-ChunkDrop-Key`
  and is gated by the group key exactly like on the LAN.
- **Safe by construction.** The engine *probes* before touching the
  radio; a driver that can't run P2P next to the normal WiFi reports
  `unsupported` (with the reason, on the dashboard card) and the WiFi
  is never touched. On is the default (`wifi_direct = "auto"`), off via
  the dashboard card, `engine.toml`, or `--wifi-direct off`.

### 6.1 How a link forms (arbitration, hub-free)

Each engine advertises a marker — `ChunkDrop-<id8>` where `<id8>` is 8
hex chars of its device ID, plus `-C` when it *can take the client
role* — in the Wi-Fi Direct beacon (Linux: the P2P device name;
Windows: the legacy SSID + a custom vendor information element, OUI
`50:6F:9A`, OUI type `0x11`). Linux reads the peer marker from
wpa_supplicant's `Peer.DeviceName` and from raw/unrecognized vendor IEs
(`Peer.VSIE`, where the Windows custom IE lands), with WPS vendor
extensions (`Peer.VendorExtension`) and `Peer.IEs` scanned as fallbacks.
When a peer with the marker is seen:

| Situation | Outcome |
|---|---|
| Peer has no `-C` (Windows build: advertise-only) | Peer must be the group owner → we join it |
| Both have `-C` (Linux ↔ Linux) | Smaller device ID becomes group owner, the other joins — both sides compute the same answer, no negotiation |
| Neither has `-C` (Windows ↔ Windows) | Both just advertise; the dashboard honestly reports that a link needs a newer build or a manual join |

### 6.2 Platform notes

**Windows (group owner).** The engine drives WinRT's
`WiFiDirectAdvertisementPublisher` (Windows 10+) through a small
embedded PowerShell script — autonomous group owner + legacy mode,
which is what makes the group connectable by non-Windows peers and
runs Windows' own DHCP on the group (`192.168.137.x`-style), so joiners
get addresses with no work on the Windows side. The script is written
to a unique temp file per link session and removed on stop; stopping
kills the publisher process so nothing advertises in the background.
The probe checks for PowerShell, the WinRT Wi-Fi Direct types and a
visible 802.11 adapter (`Get-NetAdapter`). First run may pop a Windows
firewall prompt for the engine — allow it (§Setup in DEVICE-TESTS.md).
A client connecting shows up as a `Local Area Connection* N` / `Wi-Fi
Direct` virtual adapter; the dashboard card turns `up` when it has an
IPv4 address (the watcher also recognises an adapter that already
exists).

**Linux (group owner or client).** The engine talks to
`wpa_supplicant` over the system D-Bus (the same instance
NetworkManager drives; wpa_supplicant must be built with CONFIG_P2P —
every mainstream distro is). The probe checks for the `ip` binary,
system D-Bus reachability, a managed Wi-Fi interface and read access to
`P2PDeviceConfig` (which also verifies CONFIG_P2P + permissions). All
D-Bus calls and helper processes are time-bounded so a wedged daemon
or DHCP client cannot stall teardown; address bring-up (DHCP/IPv4LL)
runs off the signal loop and is canceled if the group ends. Two
privileges are needed, once:

```sh
# talk to wpa_supplicant (its D-Bus policy allows the netdev group):
sudo usermod -aG netdev $USER      # log out/in afterwards
# bring the p2p group interface up + assign its address:
sudo setcap cap_net_admin=ep ./engine
```

As the client, the engine joins the peer's group (WPS push-button) and
gets an address: **DHCP first** (a Windows group owner runs its own
server; dhcpcd/dhclient), falling back to **IPv4 link-local**
(`169.254.x.x`) when no DHCP server answers — which is the norm when
the group owner is another Linux engine, because Linux group owners
run no DHCP server. As group owner (Linux↔Linux, smaller ID), the
engine addresses its side with IPv4LL directly; both sides converge on
the same scheme without negotiating.

**macOS / other.** No public WiFi-Direct story → the card reports
`unsupported: direct link bring-up not implemented on this OS yet`.
Nothing else changes.

### 6.3 Reading the card

The dashboard's **Direct link** card (local-only, group-key gated;
`GET/POST /api/direct`) shows one of:

| State | Meaning |
|---|---|
| `off` | Toggle off — the radio is untouched. |
| `unsupported` | Host/driver can't (detail says why; re-probed every 60 s — plugging in a Wi-Fi dongle or starting wpa_supplicant is picked up without a restart). |
| `searching` | Enabled, listening for another ChunkDrop engine's marker. |
| `group-owner` | Advertising a group, waiting for the peer to join (or, Windows: advertising — this build only advertises). |
| `client` | Joined the peer's group. |
| `up` | Link formed and the group interface has an address — the detail names it (`direct link up on p2p-wlan0-0`); discovery + sync now flow over it. |

Troubleshooting: the detail line on the card is the honest reason —
missing `ip` (iproute2), wpa_supplicant absent/no netdev group/P2P
config access, no CAP_NET_ADMIN, PowerShell missing / WinRT types
unavailable / no 802.11 adapter (Windows), probe timeout, IPv4LL
address conflict (a fresh address is picked on retry), or "vendor IE
rejected" (Windows still advertises via the legacy SSID, but the
warning stays in the detail; without the custom IE Linux peers may not
recognise the marker through wpa_supplicant's D-Bus peer properties).
The normal WiFi connection is never replaced or torn down by any of
these paths. Remember: a pinned `bind_ip`/`--bind` limits HTTP
reachability over the runtime P2P interface; leave it auto if you use
Direct link.

---

## 7. What's safe / what to keep private

- **The QR link is the transfer's secret.** Anyone on the LAN with the
  link can fetch (only) that session's files. It lives in the URL
  *fragment* (`#/`), so it never appears in server logs or HTTP
  requests to other hosts.
- **An upload link works the other way: anyone with it can push files
  onto that PC** until you close the link (24 h max). Close it when the
  phone is done; the files land in the sync folder, so treat it like
  any other way a file can appear there.
- **The group key opens the sender side** (session creation). Keep it
  out of chats you don't trust; rotate on member exit (§2.1).
- The engine binds LAN interfaces and serves plain HTTP — fine for the
  LAN threat model, **not** for exposure to the internet (M2 brings TLS
  via the hub; `docs/SECURITY.md` §2 accepted risks).
- The receiver-side engine writes nothing to disk except its config; the
  sender streams from disk, never caching copies of what you send.

---

## 8. CLI reference

```
engine                  start the sender dashboard server
engine keygen           print a fresh 32-byte group key
engine version
engine help
engine --port <n>       bind a different port (default 8090 / config)
engine --bind <ip>      advertise a specific LAN IP in the QR
engine --wifi-direct auto|off   Direct link on/off (default: config, auto)
engine --gui            force tray + control window (needs a desktop session)
engine --no-gui         disable tray + window (headless behavior)
engine --debug          shorthand for --log-level debug
engine --log-level debug|info|warn|error
```

Exit codes: 0 clean shutdown (`Ctrl+C`/SIGTERM/tray Quit) or a second
launch handing focus to the running desktop instance, 1 fatal startup error
(port busy, config unreadable). A busy port retries binding all
interfaces once before giving up.

---

## 9. FAQ

**Does the sender upload anything anywhere?** No. Bytes stream from the
sender's disk to the receiver's browser over your LAN. No server, cloud,
or relay sees file content in M0.

**Multiple receivers at once?** Same QR works for several devices; each
gets its own progress in the sender dashboard. (True multi-receiver
*sourcing* from each other is a later milestone.)

**Can I receive on the sender machine?** Yes — "Open on this device" or
the copied link in a local browser (§4.2).

**Big file limit?** RAM holds hashes + session state (a few MB per
session regardless of file size); files stream chunk-by-chunk. No
practical size cap.

**Does it work offline?** Both devices need the LAN, nothing else. No
internet required — airplane-mode Wi-Fi hotspot works (§ who uses this:
field teams).

**Where do I report bugs?** Open an issue with engine version, OS,
browser, and the exact step from this guide.

---

## 10. Milestone status (what's implemented)

| Area | Status |
|---|---|
| LAN send: files/folder → QR → browser save | ✅ M0 |
| Store-mode ZIP packing (many small files) | ✅ M0 |
| Session keys, 24 h expiry, cancel (sender **and** receiver) | ✅ M0/M0.2 |
| Native pick dialogs on the engine (dashboard remote control) | ✅ M0.1 |
| LAN discovery + peers panel (who's online) | ✅ M0.1 |
| Sync folder `~/Downloads/chunk-drop-files` (PC↔PC) | ✅ M0.1 |
| Dashboard: selection frame + Reset, Cancel, Activity feed | ✅ M0.2 |
| PWA install (iOS Safari, Android Chrome/Firefox) | ✅ M0.2 |
| Activity as a separate frame below the Clients card | ✅ M0.2 |
| Engine in Docker (LAN machine, deploy/) | ❌ removed in M2 — engine is a plain binary (§3.1) |
| VPS hub: presence + WebRTC signaling + WSS relay fallback | ✅ step ③ (`DEPLOY-VPS.md`) |
| Upload direction (phone → PC) | ✅ M1 |
| Internet mode via VPS hub | ✅ M2 steps ①–⑤ (presence, tunnel, relay fallback, global mesh mode, live speed columns) |
| Direct link (engine↔engine WiFi Direct, different WiFi networks) | ✅ feature D — Windows↔Linux + Linux↔Linux paths built; real-radio pass pending (DEVICE-TESTS.md §G) |
| Desktop tray + Engine control window (Windows, Linux/X11, macOS; GUI start mode) | ✅ built — device pass pending (DEVICE-TESTS.md §H) |
| Rotating `engine.log` (1 MiB × 3) + live debug toggle | ✅ built |
| Resume-after-close for receivers | ⬜ M3 |
| Real-device test matrix (iPhone/Android/Windows engines) | ⬜ needs hardware |
| Service worker / offline caching | ⬜ deliberately none (§4.9) |

See `docs/PLAN.md` §3 for the full roadmap and `docs/M0-TASKS.md` for
the build checklist this release passed.