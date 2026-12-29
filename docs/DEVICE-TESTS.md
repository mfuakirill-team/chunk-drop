# Device acceptance script — M0/M1 (run on real hardware)

Everything below is built and unit-tested; this is the human pass on
real devices. ~30 minutes with two laptops + a phone. Tick as you go.

## Setup (5 min)

- [x] Copy the right binary to each machine: `chunkdrop-linux-amd64` (Linux),
      `chunkdrop-windows-amd64.exe` (Windows). `bin/` after `make engine*`.
- [x] First run on each machine: `chunkdrop-linux-amd64 keygen` → paste the same key
      into every machine's `engine.toml` (`USAGE.md` §2.1).
- [ ] Windows only: allow the firewall prompt for private networks.
- [x] Both engines running → each dashboard's **LAN clients** card
      lists both (beacons, UDP :8091).

## A. Send → receive (M0 core)

- [x] **Desktop → desktop**: pick files on PC-A, scan/open link on
      PC-B → files land in a chosen folder, tree structure intact
      (`USAGE.md` §4).
- [ ] **Desktop → iPhone Safari**: scan QR → save a file; the
      downloaded file opens from Files (per-file `<a download>`).
- [x] **Desktop → Android Chrome**: same.
- [x] **Many-small batch (≥ 60 files) → phone**: pick a photo folder,
      start; the phone should get **one ZIP** (auto per-receiver
      packing, M1) — check the download is `bundle.zip` with the tree
      inside, while a desktop receiver of the *same session* still
      gets the tree (`USAGE.md` §4.2).
- [x] **4 GB single file → desktop receiver**: completes; spot-check
      the last chunk (file size exact).

## B. Robustness hiccups

- [x] **Airplane-mode the phone 5 s mid-transfer** → resumes, finishes
      (20 s network-patience window — if it ever gives up, the phone
      shows the real error and re-picking restarts the link cleanly).
- [ ] **Close the receiver tab mid-transfer, reopen the link** → clean
      restart, nothing corrupt on disk (resume-after-close is M3 by
      design).
- [ ] **Ctrl+C the sending engine mid-transfer** → receiver surfaces
      the error, no partial junk beside the target.
- [x] **Wrong session key**: open a `/r/` link with an edited key →
      generic `401` body, no listing, no path hints.

## C. Receive from a phone (M1 upload)

- [x] Dashboard **Open a phone upload link** → scan with the phone →
      pick a few photos → **progress on both screens** → done.
- [x] Photos appear in the engine's **sync folder**
      (`~/Downloads/chunk-drop-files`), Activity feed logs them.
- [x] **Propagation**: a second engine with the same group key picks
      the photos up within ~5 s (sync mesh).
- [x] **Close link** right after → the phone's next chunk/finish/start
      gets `401` (or a clean error), a *new* slot rejects the old key,
      and the dashboard card stays closed (mint button — it must NOT
      re-mint a QR on its own after you pressed Close).
- [x] **One link, several batches**: after a transfer finishes, "Send
      more" on the *same* link starts a fresh batch (the dashboard's
      QR is unchanged — no re-scan needed), and the Activity line
      shows `✓ phone sent N file(s) … batch done, link still open`.
- [x] **Names while pushing**: the phone shows which file is being
      sent (and the chosen names while hashing), and the dashboard's
      ▼ line lists the incoming name(s) — verify a wrong pick is
      noticeable on both screens.
- [x] **Phone mtime**: photos' **modified** date is their original date
      (not "now"); on Windows the **created** date is original too
      (on Linux/macOS the "created"/birth column is always "now" —
      filesystem limitation, `USAGE.md` §5.11).

## D. PC↔PC sync folder

- [x] Drop a file in PC-A's sync folder → appears on PC-B ≤ 10 s.
- [x] **Delete** a file on PC-A → gone on PC-B within a sync round;
      bring PC-B offline first, delete, restart PC-B → deletion still
      propagates (tombstone replay, 24 h).
- [x] **Older build check** (if any machine still runs a pre-`8bb4a28`
      binary): upgrade it — mixed meshes can resurrect deleted files.

## E. Engine-side extras (local-only surface)

- [x] `Pick files…`/`Pick folder…` open a native dialog **on the
      engine machine**.
- [x] From another device: any dashboard API (`/api/peers`,
      `/api/upload/new`) returns the generic **404** even with the
      group key (`USAGE.md` §5.0) — remote `/r/` and `/u/` pages still
      work.
- [x] **Disk-space gate**: start a batch declaring more bytes than the
      destination drive has free (curl `/api/upload/start` with a big
      declared size — verified live: 40 GiB batch against ~45 GiB free
      with a 30 GiB batch in flight → 400 `not enough disk space:
      need… free… reserved… available…`; dashboard gets the error
      line; after closing the 30 GiB link the 40 GiB batch starts).
      (`SECURITY.md` §6, `USAGE.md` §5.11)

## F. Restart behavior

- [x] `Ctrl+C` engine → dashboard tab shows dead API; restart → new QR
      for new transfers, **sync folder intact**, no leftover
      `hashes/uploads/` staging.
- [ ] 24 h later (or if you skip waiting: edit the TTL in code) — old
      session keys rejected with `401`.

## G. Direct link (engine↔engine WiFi Direct, feature D)

Two laptops in radio range on **different** WiFi networks (or one on a
phone hotspot) — nothing else. The engine's own WiFi must stay
connected the whole time. `USAGE.md` §6 explains the mechanism.

Setup:

- [ ] Linux: `sudo usermod -aG netdev $USER` (re-login) +
      `sudo setcap cap_net_admin=ep ./chunkdrop-linux-amd64`; `wpa_supplicant`
      running with CONFIG_P2P (normal distro default); `ip` from
      iproute2 and ideally `dhcpcd` or `dhclient` in PATH. Dashboard
      card shows the state with a **detail line** at all times — never
      blank.
- [ ] Windows: PowerShell 5.1 + `Get-NetAdapter` available (standard
      Windows 10/11); first start → allow the firewall prompt for the
      engine.
- [ ] Both engines on (`wifi_direct` default `auto`), each in a
      different network.
- [ ] Start one engine with `--wifi-direct off` on Linux/Windows with
      no `bind_ip`/`--bind`: log says it binds all interfaces because
      Direct link is available; toggle Direct link **on** on the
      dashboard without restarting → it probes and starts normally
      (the P2P interface is reachable over HTTP).

Tests:

- [ ] **Linux ↔ Linux, different networks**: cards converge — the
      smaller-ID8 engine reports `group-owner` (advertising), the
      other `client` → both `up` with the `p2p-wlan0-…` interface name
      in the detail. Each engine's **LAN clients** card now lists the
      peer **through the P2P interface** (beacons ride it), while each
      is STILL connected to its own WiFi. Kill the P2P link on one
      side (dashboard toggle off → on): the other returns to
      `searching`, then re-forms (roles may swap — same rule decides).
- [ ] **Windows (GO) ↔ Linux (client)**: the Linux engine sees the
      Windows marker (no `-C`) → `client` → `up`; the Windows card
      shows the `Local Area Connection*` group adapter. Transfer a
      file over it (PC↔PC sync folder or a receive link with the
      machine's LAN IP replaced by the P2P address from the card
      detail — `192.168.137.x` from Windows' DHCP, or `169.254.x.x`
      IPv4LL on Linux↔Linux).
- [ ] **Group key still gates the link**: stop the key server on one
      side (`USAGE.md` §5.0) — the P2P peer disappears from the peers
      card even though the radio link is up (401s), proving pairing is
      transport, not trust.
- [ ] **Normal WiFi untouched through all of it**: internet still
      works on both machines the entire time; the card never reports a
      state without a reason (check the detail during `searching`).
- [ ] **Windows ↔ Windows**: both cards honestly report
      advertise-only (`group-owner` + detail saying this build only
      advertises) — no fake `up`.
- [ ] **Off really is off**: toggle `off` on both → no Wi-Fi Direct
      virtual adapters appear (`ip addr` / `Get-NetAdapter
      -InterfaceDescription '*Wi-Fi Direct*'`); normal WiFi carries on.
- [ ] **No leftover publisher on Windows**: after toggle off (or
      engine quit), no `powershell` process running
      `chunkdrop-direct-advertise-*.ps1`, and no such temp script left
      in `%TEMP%`; the virtual adapter disappears. Starting a second
      link session creates a fresh script path.

Known-risk areas for iteration (device feedback wanted): whether
Windows' legacy-mode publisher accepts the vendor IE (if the card
shows "vendor IE rejected" — now kept in the detail — the legacy SSID
still carries the marker, but Linux's wpa_supplicant D-Bus peer
properties may not expose the SSID, so verification of that fallback
is pending), whether Windows' custom IE shows up in wpa_supplicant's
`Peer.VSIE` on each distro's wpa_supplicant build, PBC join latency of
a legacy GO from wpa_supplicant, DHCP vs IPv4LL timing on a joined
group, and the exact naming of the Windows group adapter across driver
builds.

## H. Desktop tray + control window (GUI start mode)

Windows 10/11, Linux Cinnamon/X11 and macOS (Apple Silicon) are the
desktop targets. The control window uses the same rendered layout on all
three; `USAGE.md` §3.2 explains the expected behavior.

Windows:

- [ ] **Double-click** `chunkdrop-windows-amd64.exe` in Explorer → the console
      window disappears immediately; a tray icon and the Engine control
      window appear; the dashboard opens in the default browser.
- [ ] The control window shows the dashboard URL (**Open** opens the browser,
      **Copy** copies to the clipboard), sync folder (**Open**), config path
      (**Open**), Debug checkbox, **Show logs** button (collapsed by default),
      **SHARE EXE WITH KEY** button, and a status line with version + Direct
      link state.
- [ ] **SHARE EXE WITH KEY** → save dialog prefilled with
      `chunk-drop-SHARE-<group-key>.exe`; saving creates that file in the
      chosen directory; copying it to a clean machine and running it sets
      the group key and offers to rename it to `chunkdrop-windows-amd64.exe`.
- [ ] **X** hides the window to the tray (engine keeps running); clicking the
      tray icon reopens/focuses it.
- [ ] Tray right-click menu: **Open window / Open dashboard / Open sync
      folder / Open config folder / Quit**; hover tooltip is the dashboard
      URL; clicking the icon opens the window. **Quit** shuts the engine down
      cleanly (port released).
- [ ] **Terminal launch** (`cmd`/PowerShell) → console stays attached and
      output/exit/`Ctrl+C` are unchanged; tray icon appears; browser opens
      unless `--no-browser`; no control window at startup.
- [ ] **Second launch** while the first is in the tray → the existing window
      comes to the front and the second process exits 0; no port conflict.
- [ ] **Debug checkbox**: tick → debug lines start streaming immediately in
      the logs pane/`engine.log`, an in-flight browser transfer and a Direct
      link are not interrupted; `engine.toml` shows `log_level = "debug"`.
      Untick → back to info, `log_level = "info"`. Restart → checkbox state
      reflects the saved value. `--debug`/`--log-level` on the command line
      still win for that run.
- [ ] **Logs pane** shows the same timestamped lines as the terminal and
      follows new lines; `%APPDATA%\chunkdrop\engine.log` exists in all modes
      (also with `--no-gui`) and rotates at ~1 MiB × 3 files (let debug run
      or fill it to confirm `engine.log.1`/`.2` and the cap).
- [ ] `--gui` from a terminal opens the window; `--gui --no-gui` errors
      clearly; `--no-gui` gives the old headless behavior (no tray/window,
      multi-instance allowed).
- [ ] Kill the engine (Task Manager) after a double-click launch → no
      orphan console window remains.

Linux (Cinnamon/X11 at minimum, XWayland acceptable):

- [ ] Terminal launch → tray icon + browser opens (unless `--no-browser`),
      no control window until chosen from the tray; console behavior
      unchanged.
- [ ] `--gui` or double-click/file-manager launch (no TTY) → tray icon +
      control window + browser dashboard unless `--no-browser`;
      Open/Copy/sync/config/Debug/Show logs/SHARE EXE WITH KEY/X-to-tray/tray
      Quit behave as on Windows (Copy works by pasting into another app via
      Ctrl+V). Saves a copy named `chunk-drop-SHARE-<group-key>`; running
      that copy sets the group key and offers to rename itself to
      `chunkdrop-linux-amd64`.
- [ ] Tray right-click menu works (not an empty popup): **Open window / Open
      dashboard / Open sync folder / Open config folder / Quit**; left click
      opens/focuses the control window without crashing.
- [ ] Control window layout is not clipped or squeezed at both collapsed and
      logs-expanded sizes. The window is width-resizable, starts fitted to
      the screen, wraps/stacks controls on narrow widths, and has no blank
      area below the controls. Button click hits the right control.
- [ ] Second launch focuses/shows the existing window and exits 0.
- [ ] No StatusNotifierWatcher/tray host on the session bus (e.g. stop the
      tray applet/panel host) → the control window opens directly and still
      works; Quit via the window close button shuts the engine down.
- [ ] Logout/SSH (`SSH_TTY`/no `DISPLAY`/no session bus) → unchanged headless
      behavior, no GUI/DBus errors in the way.
- [ ] `engine.log` lives in `~/.config/chunkdrop/`, rotates 1 MiB × 3, and
      `--no-gui` still writes it.
macOS (Apple Silicon; menu-bar icon + control window helper):

- [ ] Terminal launch (`./chunkdrop-darwin-arm64`) → menu-bar icon + browser
      opens (unless `--no-browser`), no control window at startup; console
      output/exit/`Ctrl+C` unchanged.
- [ ] `--gui` or Finder/double-click launch (no TTY) → menu-bar icon +
      control window + browser dashboard unless `--no-browser`;
      Open/Copy/sync/config/Debug/Show logs/SHARE EXE WITH KEY/close-to-menu
      bar/Quit behave as on Windows (Copy works by pasting into another app
      via Cmd+V). The save panel is prefilled with
      `chunk-drop-SHARE-<group-key>`; running that copy sets the group key
      and offers to rename itself to `chunkdrop-darwin-arm64`.
- [ ] Menu-bar icon opens the menu: **Open window / Open dashboard / Open
      sync folder / Open config folder / Quit**; tooltip is the dashboard
      URL. **Quit** shuts the engine down and leaves no orphan helper process.
- [ ] Control window layout is not clipped or squeezed at both collapsed and
      logs-expanded sizes; it starts fitted to the screen, is width-resizable,
      wraps/stacks controls on narrow widths, snaps the collapsed height back
      to content, and logs expand/shrink on toggle. Button click hits the
      right control.
- [ ] Second launch focuses/shows the existing window and exits 0.
- [ ] SSH launch stays headless/terminal; Direct link card stays
      `unsupported`.

---

**When all boxes tick**: M0 + M1 device acceptance is done. After
that: cut the `v0.1.0` release (owner, in the GitHub UI — the Release
workflow builds and attaches the binaries automatically) and finish the
remaining M2/hub follow-ups in `docs/PLAN.md`.
