# ChunkDrop

**Chunked, resumable, torrent-style file transfer for a private group of people.**
A small desktop program ("engine") sends files to any phone or PC through a browser
("just scan the QR") — and phones push files *into* the PC the same way — over the
local network today and over the internet later.
Optional USB-stick "sneakernet" mode for carrying chunks physically.

> Status: **M0 + M1 built** — LAN transfers work end-to-end in both directions
> (PC→phone and phone→PC) plus automatic PC↔PC sync-folder mesh.
> Internet mode (VPS hub) is M2; see `docs/PLAN.md` §3 for the roadmap.

## Supported

| Engine (sender/receiver PC) | Browsers (phones + PCs) |
|---|---|
| Windows, Linux, macOS (single portable binary — no install) | any modern browser: Android Chrome, iPhone/iPad Safari, desktop Chrome/Firefox |

## Quick start (5 minutes)

**What you need:** the sending machine runs the engine (Windows, Linux, or
macOS); every other device only needs a browser on the same network.

### 1. Get a binary

Download a ready binary from the
[Releases page](../../releases) — raw files, no installer:

- tagged releases (`v*`) are stable builds,
- **dev-build** is the rolling prerelease of the latest `main` (includes
  `SHA256SUMS` to verify).

Or build it from this checkout (Go 1.27+ and Node 20.19+ once, for the web app):

```bash
make engine-win       # → bin/chunkdrop-windows-amd64.exe
make engine-linux     # → bin/chunkdrop-linux-amd64 + -arm64
make engine-mac       # → bin/chunkdrop-darwin-arm64
```

### 2. Set the group key (once per machine)

Either set it **in the dashboard** once the engine runs (recommended —
the engine writes `engine.toml` for you and rekeys live), or by hand:

```bash
./bin/chunkdrop-linux-amd64 keygen          # prints a fresh key
nano ~/.config/chunkdrop/engine.toml     # paste it → group_key = "…"
```

On Windows the config is `%APPDATA%\chunkdrop\engine.toml` (use Notepad).
The engine tells you this on first run — it writes the template itself
(with the default hub already filled in: internet mesh on out of the
box).

### 3. Run it and send

```bash
./bin/chunkdrop-linux-amd64      # terminal launch: tray icon + dashboard in browser
```

On Windows, **double-click** `chunkdrop-windows-amd64.exe` (on Linux or
macOS, double-click the binary in a file manager): it hides the console on
Windows, sits in the tray (menu-bar icon on macOS), opens the dashboard in
the default browser unless you pass `--no-browser`, and shows a small
**Engine control window** (dashboard address, sync folder, config path,
**SHARE EXE WITH KEY**, live Debug checkbox, collapsible logs). **SHARE EXE
WITH KEY** saves a copy named `chunk-drop-SHARE-<group-key>[.exe]`; running
that copy initializes the group key on another machine and offers to rename
itself to the normal platform name (`chunkdrop-windows-amd64.exe` /
`chunkdrop-linux-amd64` / `chunkdrop-darwin-arm64`). A terminal launch keeps
the console and opens the dashboard in the browser unless you pass
`--no-browser`; `--no-gui` disables tray/window entirely. Closing the window
hides it to the tray/menu-bar icon; **Quit** in the tray menu exits. A second
launch focuses the running window instead of starting another engine.
Details: `docs/USAGE.md` §3.2.

The engine prints the dashboard URL (`http://<lan-ip>:8090/`):

1. Open that URL in a browser on the sending machine.
2. Paste the group key once (the browser remembers it).
3. **Pick files…** → selection shows in its own frame → **Start transfer**
   → a QR code appears (**Cancel** ends it any time).
4. On the phone, scan the QR (or open the link / "Copy link").
5. The phone shows the file list → **Save all…** → done.
   (Phones can also install the page as an app: "Add to Home Screen"
   — see `docs/USAGE.md` §4.9.)

4 GB or 400 small files — same flow; a dropped Wi-Fi moment resumes,
nothing is ever uploaded to a server. The engine also always writes a
rotating `engine.log` next to its config (§3.2/§3 log notes). All options,
browser differences, firewall/unboxing troubleshooting: **`docs/USAGE.md`**.

### 4. The other direction: phone → PC (M1)

On the dashboard, the **Receive from a phone** card opens a link (QR).
The phone scans it, picks files, and pushes them **into** the PC — they
land in the sync folder and propagate to your other engines automatically.
One link is reusable for several batches ("Send more" on the phone);
**Close link** kills the phone's key instantly. While a push is in
flight, both screens show file names, so you can verify the right
files are moving.

Docker is used only for the **VPS hub** (presence + WebRTC signaling,
not the engine): `deploy/` + `docs/DEPLOY-VPS.md`.

## Why

The group needs to move files between Windows/Linux/macOS PCs and Android/iOS phones:

- one-shot transfers (receive a file, save it, done — nothing runs 24/7 on phones),
- mixed content: sometimes one multi-GB file, sometimes hundreds of small ones,
- mostly in the same room (scan a QR from the PC screen), sometimes across cities,
- **zero additional budget** — everything runs on hardware/services already owned.

Nothing on the market fits: LocalSend (LAN-only, no chunked resume), Syncthing
(sync-oriented, weak on iOS), Resilio Sync (closed source, paid tiers), croc
(no GUI, no swarm). See `docs/PLAN.md` for the full landscape analysis.

## Shape in one picture

```
LAN (primary, M0)                          Internet (M2)
─────────────────                          ─────────────
┌────────────────┐    QR code              ┌────────────────┐
│ Engine (Go)    │────────────────┐        │ Engine (Go)    │
│ Win/Linux/mac  │                │        │ Win/Linux/mac  │
│ single binary  │                ▼        └───────┬────────┘
│                │      ┌──────────────┐          │ signaling only
│ serves web UI  │◄─────│ Phone browser│          ▼ (bytes go P2P)
│ on :8090       │ HTTP │ / installed  │   ┌───────────────┐
└────────────────┘      │ PWA          │   │ VPS hub (Go)  │
                        └──────────────┘   │ Docker, no    │
                                           │ file storage  │
                                           └───────────────┘
```

- Files travel as **4 MiB chunks, SHA-256-verified, individually retried** —
  a dropped WiFi moment doesn't restart a 4 GB transfer.
- **Pairing = the QR code itself**: it contains a per-transfer secret that never
  appears on the wire.
- **PC↔PC sync mesh**: a shared sync folder (`~/Downloads/chunk-drop-files`)
  propagates between your engines automatically — including files pushed
  from phones.
- The VPS **never stores user files**; it only pairs endpoints and relays
  encrypted bytes when a direct P2P connection fails.
- Later phases: multi-receiver swarms (receivers fetch missing chunks from each
  other) and USB sticks as a "transport peer".

## Documentation index

| File | Contents |
|---|---|
| `docs/PLAN.md` | Master plan: locked decisions, milestones, scope, risks |
| `docs/ARCHITECTURE.md` | Components, data flows, tech choices and why |
| `docs/PROTOCOL.md` | Wire protocol: manifest format, endpoints, chunking, pairing |
| `docs/SECURITY.md` | Threat model, auth model, sanitization rules, accepted risks |
| `docs/DEPLOY-VPS.md` | VPS deployment: Docker (hub) + existing nginx, configs included |
| `docs/M0-TASKS.md` | Concrete build checklist for the first milestone |
| `docs/M1-TASKS.md` | Build checklist for phone→PC push + sync mesh (M1) |
| `docs/DEVICE-TESTS.md` | Real-hardware acceptance script (the human pass) |
| `docs/USAGE.md` | **Full usage guide** — troubleshooting, options, details behind every quick-start step |

## Ground rules (from the requirements discussion)

1. **Zero monthly cost.** Own VPS (already paid, dedicated IP, own domain),
   free public STUN, binaries hosted on GitHub Releases or the VPS itself.
   Windows SmartScreen warning: accepted (one-time "Run anyway" per person).
2. **No app stores.** Phones use the browser / installed PWA. iOS needs no
   Apple developer account this way.
3. **Not BitTorrent.** Torrent-*like* semantics (chunks, hashes, resume, later
   swarms) but a closed, private protocol — no DHT, no trackers, no piracy
   association, nothing for ISPs to shape.
4. **The VPS is a pipe, not a disk.** It relays encrypted traffic and stores
   nothing.
5. **Auth = keys, not labels.** Group key + per-transfer session key. A
   User-Agent/version check is treated as metadata, never as a gate.
