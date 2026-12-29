// Command engine is the ChunkDrop desktop program (Windows, Linux, macOS):
// LAN HTTP server, manifest/chunk API, QR pairing, sender dashboard.
//
// Usage:
//
//	engine                start the sender dashboard server
//	engine keygen         print a fresh 32-byte base64url group key
//	engine --port 8090    override the port
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"

	"chunkdrop/internal/activity"
	"chunkdrop/internal/api"
	"chunkdrop/internal/config"
	"chunkdrop/internal/device"
	"chunkdrop/internal/direct"
	"chunkdrop/internal/discovery"
	"chunkdrop/internal/diskspace"
	"chunkdrop/internal/gui"
	"chunkdrop/internal/hubclient"
	"chunkdrop/internal/lanip"
	"chunkdrop/internal/logx"
	"chunkdrop/internal/picker"
	"chunkdrop/internal/ratemeter"
	"chunkdrop/internal/relay"
	"chunkdrop/internal/session"
	"chunkdrop/internal/share"
	"chunkdrop/internal/syncmesh"
	"chunkdrop/internal/tunnel"
	"chunkdrop/internal/upload"
	"chunkdrop/internal/webui"
)

func main() {
	if code, ok := gui.RunMacHelper(); ok {
		os.Exit(code)
	}

	log.SetFlags(0)
	log.SetPrefix("engine: ")

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "keygen":
			key, err := config.Keygen()
			if err != nil {
				log.Fatal(err)
			}
			fmt.Println(key)
			return
		case "version":
			printVersion()
			return
		case "help", "-h", "--help":
			usage()
			return
		}
	}

	// Sinks: ring buffer from process start (the desktop window reads
	// it) and the always-on rotating engine.log next to engine.toml in
	// every mode. stderr output stays exactly as before.
	logx.EnableRing(500)
	logx.CaptureStandardLog()
	if cfgPath, perr := config.ConfigPath(); perr == nil {
		logPath := filepath.Join(filepath.Dir(cfgPath), "engine.log")
		if oerr := logx.OpenFile(logPath, 1<<20, 2); oerr != nil {
			log.Printf("log file unavailable (%s): %v", logPath, oerr)
		}
		defer logx.CloseFile()
	}

	fs := flag.NewFlagSet("engine", flag.ExitOnError)
	fs.Usage = usage // --help / -h / a bad flag all print the same help
	port := fs.Int("port", 0, "port to bind (default from config, 8090)")
	bind := fs.String("bind", "", "IP to bind + advertise in QR (default: auto)")
	logLevel := fs.String("log-level", "", "log level: debug|info|warn|error (default info)")
	debug := fs.Bool("debug", false, "debug mode — verbose logging of every step and error")
	showVersion := fs.Bool("version", false, "print the version and exit")
	noBrowser := fs.Bool("no-browser", false, "do not open the dashboard in a browser on start")
	guiFlag := fs.Bool("gui", false, "show the desktop control window + tray (requires a desktop session)")
	noGUI := fs.Bool("no-gui", false, "disable the tray icon and control window (headless behavior)")
	wifiDirect := fs.String("wifi-direct", "", "Direct link (WiFi Direct) mode: auto|off (default: from config, auto = on)")
	if err := fs.Parse(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
	if *showVersion {
		printVersion()
		return
	}
	// GNU convention: after the options, at most a subcommand may remain.
	if extra := fs.Args(); len(extra) > 0 {
		fmt.Fprintf(os.Stderr, "engine: unknown command %q — try 'engine --help'\n", extra[0])
		os.Exit(2)
	}
	// --debug is shorthand for --log-level debug; both filter everything
	// through internal/logx (docs/USAGE.md §3).
	levelOverride := ""
	if *debug {
		*logLevel = "debug"
	}
	if *logLevel != "" {
		lvl, err := logx.ParseLevel(*logLevel)
		if err != nil {
			log.Fatal(err)
		}
		levelOverride = lvl.String()
		logx.SetLevel(lvl)
	}
	// --wifi-direct overrides engine.toml (same vocabulary).
	if *wifiDirect != "" {
		if !config.ValidDirectMode(*wifiDirect) {
			log.Fatalf("--wifi-direct: unknown mode %q (auto|off)", *wifiDirect)
		}
	}

	// Desktop surface mode (tray / control window): double-click and
	// terminal launches differ only by IsTerminal(); with no desktop
	// session (or --no-gui) the engine keeps its headless behavior.
	mode, modeErr := gui.ResolveMode(*guiFlag, *noGUI)
	if modeErr != nil {
		log.Fatal(modeErr)
	}
	terminal := gui.IsTerminal()
	gui.EarlyInit(mode, terminal)
	exePath := handleSharedExe()
	var inst *gui.Instance
	if mode != gui.ModeHeadless {
		var aerr error
		inst, aerr = gui.Acquire()
		if errors.Is(aerr, gui.ErrAlreadyRunning) {
			// The existing instance was asked to show its window; exit
			// quietly without starting a second engine.
			return
		}
		if aerr != nil {
			if *guiFlag {
				log.Fatal(aerr)
			}
			log.Printf("desktop surface unavailable (%v) — continuing headless", aerr)
			mode = gui.ModeHeadless
		} else {
			defer inst.Close()
		}
	}

	if err := run(*port, *bind, *noBrowser, *wifiDirect, levelOverride, mode, terminal, inst, exePath); err != nil {
		log.Fatal(err)
	}
}

// handleSharedExe applies the group key embedded in a shared executable
// name (chunk-drop-SHARE-<key>[.exe]), then suggests renaming the file
// to the normal platform name. It returns the executable path after any
// accepted rename.
func handleSharedExe() string {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("locate executable failed: %v", err)
		return ""
	}
	key, ok := share.KeyFromName(filepath.Base(exe))
	if !ok {
		return exe
	}
	if !config.ValidKey(key) {
		log.Printf("shared executable: invalid group key in filename")
		return exe
	}
	cfgPath, err := config.ConfigPath()
	if err != nil {
		log.Printf("shared executable: config path unavailable: %v", err)
		return exe
	}
	if err := config.SaveGroupKey(cfgPath, key); err != nil {
		log.Printf("shared executable: set group key failed: %v", err)
		return exe
	}
	log.Printf("shared executable: group key set from filename")
	target := share.DefaultName()
	newPath, renamed, err := gui.SuggestRename(exe, target)
	if err != nil {
		log.Printf("shared executable: rename to %s failed: %v", target, err)
		return exe
	}
	if renamed {
		log.Printf("shared executable: renamed to %s", newPath)
		return newPath
	}
	log.Printf("shared executable: suggested rename to %s", target)
	return exe
}

func usage() {
	cfgPath, _ := config.ConfigPath()
	recvDir, _ := config.DefaultReceiveDir()
	deviceKey := ""
	if cfgPath != "" {
		deviceKey = filepath.Join(filepath.Dir(cfgPath), device.KeyFile)
	}
	fmt.Printf(`chunkdrop engine — LAN file transfer

Usage:
  engine [options]      start the sender dashboard on the LAN
  engine keygen         print a fresh group key (or set it in the dashboard)
  engine version        print the build version
  engine help           show this help

Options:
  --port N              port to bind (default: from config, 8090)
  --bind IP             IP to bind and advertise in the QR
                        (default: auto-detect; the adapter with the
                        default route wins — pin it if a VPN or virtual
                        adapter is picked instead of your real LAN IP)
  --no-browser          do not open the dashboard in a browser on start
  --gui                 open the desktop control window and tray icon
                        (a desktop session is required; errors without one)
  --no-gui              disable the tray icon and control window (headless)
                        (default: tray on terminal start, tray + control
                        window on a desktop double-click, headless over SSH
                        or without a display/session bus)
  --wifi-direct auto|off  Direct link (WiFi Direct) on/off
                        (default: from config, auto = on; on hosts whose
                        Wi-Fi driver cannot run Direct next to the normal
                        WiFi, "auto" reports unsupported and touches nothing)
  --debug               verbose logs: every request, chunk and step
  --log-level LEVEL     noise filter: debug|info|warn|error (default: info)
                        (--debug is shorthand for --log-level debug)
  --version             print the build version and exit
  -h, --help            show this help

Single-dash spellings (-port, -bind, …) are accepted too.

Files on this setup (%s):
  config:      %s
  device key:  %s
  received:    %s  (when receive_dir is unset)
`, runtime.GOOS, cfgPath, deviceKey, recvDir)
}

func printVersion() {
	fmt.Println("chunkdrop engine M1")
}

// Package main wiring note (#1.3): one shared activity feed drives both
// the dashboard status panel and engine console lines.
func run(portFlag int, bindFlag string, noBrowser bool, directFlag, levelOverride string, mode gui.Mode, terminal bool, inst *gui.Instance, exePath string) error {
	cfg, cfgPath, err := config.Load()
	if err != nil {
		return err
	}
	// Level precedence: CLI --debug/--log-level (for this run) beats
	// the persisted log_level in engine.toml (toggled by the desktop
	// window's Debug checkbox).
	if levelOverride != "" {
		if lvl, lerr := logx.ParseLevel(levelOverride); lerr == nil {
			logx.SetLevel(lvl)
		}
	} else if lvl, lerr := logx.ParseLevel(cfg.LogLevel); lerr == nil {
		logx.SetLevel(lvl)
	}
	if portFlag != 0 {
		cfg.Port = portFlag
	}
	// --wifi-direct beats engine.toml (empty = config wins; Load()
	// has already normalized typos to auto).
	if directFlag != "" {
		cfg.WiFiDirect = directFlag
	}
	if cfg.Port == 0 {
		cfg.Port = config.DefaultPort
	}

	// Device identity (M2, required): a persistent Ed25519 key pair at
	// <configDir>/device.key — the same machine keeps the same device
	// ID across restarts, both on the LAN (discovery beacons) and at
	// the hub. The beacon ID *is* the device ID, so LAN peers and hub
	// presence always join by the same identity. Without the key file
	// there is no mesh identity at all — fail loudly instead of
	// half-working (the key file never lives in the sync folder: it
	// would replicate to every device).
	ident, identErr := device.LoadOrCreate(filepath.Dir(cfgPath), lanip.Hostname())
	if identErr != nil {
		return fmt.Errorf("device identity unavailable: %w — ChunkDrop needs a persistent device identity; check write permissions on %s",
			identErr, filepath.Dir(cfgPath))
	}
	deviceID := ident.ID

	if !config.UsableKey(cfg.GroupKey) {
		log.Printf("NOTE: no group key configured yet — set one in the dashboard")
		log.Printf("      (or run `engine keygen` and paste the output into %s)", cfgPath)
	}

	// LAN IP detection (M0-TASKS.md step 3): enumerate candidates,
	// auto-pick a single one, ask the user when there are several.
	candidates, err := lanip.Candidates()
	if err != nil {
		log.Printf("LAN interface enumeration failed: %v (QR links will use localhost)", err)
	}
	advertise := bindFlag
	if advertise == "" {
		advertise = cfg.BindIP
	}
	if advertise == "" {
		if pick := lanip.Pick(candidates); pick != nil {
			advertise = pick.IP
			log.Printf("LAN address: %s (%s) — auto-picked", pick.IP, pick.Interface)
		} else if len(candidates) > 1 {
			fmt.Println("Multiple network interfaces found — pick one for the QR code:")
			for i, c := range candidates {
				fmt.Printf("  [%d] %s (%s)\n", i+1, c.IP, c.Interface)
			}
			fmt.Print("Enter number (or leave empty for 0.0.0.0): ")
			var line string
			if _, err := fmt.Scanln(&line); err == nil && line != "" {
				var n int
				if _, err := fmt.Sscanf(line, "%d", &n); err == nil && n >= 1 && n <= len(candidates) {
					advertise = candidates[n-1].IP
				}
			}
		} else if len(candidates) == 0 {
			log.Printf("no LAN candidates found; binding all interfaces")
		}
	}

	// #1.3: the shared activity feed (RAM ring buffer) — sessions,
	// sync pulls/deletes, errors all land here.
	act := activity.NewLog(200)

	// One shared disk-space ledger for both incoming paths (mesh
	// pulls and phone pushes): each destination directory's own
	// filesystem is checked, in-flight transfers reserve their
	// remaining bytes, so concurrent transfers cannot overflow a disk.
	space := diskspace.New()

	// HTTP server wiring.
	sm := session.NewManager()
	ui := webui.Handler()
	srv := api.NewServer(sm, ui)
	srv.SetGroupKey(cfg.GroupKey)
	srv.Picker = pickerAdapters{}
	srv.Activity = act // #1.3: concise feed → dashboard status panel
	// Step ③ diagnosis knob, surfaced in the hub status card (step ⑤).
	srv.RelayOnly = os.Getenv(relayOnlyEnv) != ""
	// Dashboard is local-only by default (it controls this PC).
	srv.AllowRemoteDashboard = cfg.AllowRemoteDashboard

	// Shared-folder state (key-independent): feeds the syncmesh
	// runner and the dashboard; a dashboard rekey does not touch it.
	var local *syncmesh.Local
	if dir, derr := syncmesh.SyncDir(); derr != nil {
		log.Printf("sync dir unavailable: %v", derr)
	} else if l, lerr := syncmesh.NewLocal(dir, lanip.Hostname(), deviceID); lerr != nil {
		log.Printf("sync scan failed: %v", lerr)
	} else {
		local = l
		srv.Sync = l
		log.Printf("sync folder: %s", dir)
		// Where the config that shapes this run lives — right after
		// the sync folder, so a user reading top-down sees both.
		log.Printf("config: %s", cfgPath)
		act.Add(activity.KindInfo, "sync folder: "+dir)
	}

	handler := srv.Handler()

	// Mesh runtime (M2): LAN discovery + hub/tunnel + sync runner,
	// built per group key. The dashboard can replace the key at
	// runtime (POST /api/key) — the mesh is stopped and rebuilt live,
	// no engine restart. One instance lives at a time (keyApplier).
	// The global mesh mode (M2 step ④ rework: engine.toml mesh_mode)
	// shapes every incarnation the same way and is switchable live
	// (modeApplier via POST /api/mode).
	deps := meshDeps{
		cfg:      cfg,
		ident:    ident,
		deviceID: deviceID,
		name:     lanip.Hostname(),
		port:     cfg.Port,
		srv:      srv,
		act:      act,
		space:    space,
		local:    local,
		handler:  handler,
		mode:     cfg.MeshMode,
		cfgPath:  cfgPath,
	}
	applier := &keyApplier{cfgPath: cfgPath, deps: deps}
	applier.rekey(cfg.GroupKey)
	srv.OnKey = applier.Stage
	srv.SetMeshMode(cfg.MeshMode)
	srv.OnMode = (&modeApplier{
		cfgPath: cfgPath,
		keys:    applier,
		deps:    &applier.deps,
		srv:     srv,
	}).Apply

	// Direct link (feature D): WiFi Direct between engines on
	// DIFFERENT WiFi networks, next to each engine's normal WiFi.
	// Device-level, NOT part of the per-key mesh incarnations — the
	// radio link exists regardless of the group key, and trust on it
	// is enforced per request (X-ChunkDrop-Key) exactly like on the
	// LAN. The OS backend is registered by GOOS (Linux:
	// wpa_supplicant over D-Bus; Windows: WinRT via PowerShell;
	// elsewhere: none → "unsupported" with the reason).
	directBackend := direct.NewBackend()
	directMgr := direct.New(cfg.WiFiDirect != config.WiFiDirectOff,
		direct.Self{ID: deviceID, Name: lanip.Hostname()},
		log.Printf, directBackend)
	directCtx, directCancel := context.WithCancel(context.Background())
	defer directCancel()
	go directMgr.Run(directCtx)
	srv.DirectStatus = directMgr.Status
	srv.OnDirect = (&directApplier{cfgPath: cfgPath, mgr: directMgr}).Apply

	// Phone→PC push (M1, PROTOCOL.md §4 upload table): RAM-only upload
	// sessions, gated by the upload key minted via /api/upload/new.
	// Uploads land in the sync folder (so they propagate mesh-wide)
	// unless receive_dir overrides it. Leftover staging dirs from a
	// previous run are cleared — nothing can be in flight at startup.
	srv.Uploads = upload.NewManager()
	srv.Uploads.Space = space
	uploadDest := cfg.ReceiveDir
	if uploadDest == "" {
		if srv.Sync != nil {
			uploadDest = srv.Sync.Dir
		} else if d, derr := config.DefaultReceiveDir(); derr == nil {
			uploadDest = d
		}
	}
	srv.UploadDest = uploadDest
	srv.MaxUploadBytes = cfg.MaxUploadBytes
	srv.Uploads.CleanStale(uploadDest)
	if srv.Sync == nil || !strings.EqualFold(srv.Sync.Dir, uploadDest) {
		log.Printf("phone uploads land in: %s", uploadDest)
	}

	bindAddr := lanip.BindAddr(candidates, advertise, cfg.Port)
	// Direct link (feature D): the P2P group interface appears at
	// runtime with its own address (169.254.x / 192.168.137.x) — a
	// single-IP bind would make the engine unreachable over it and
	// starve the whole mesh path. On a Direct-link-capable host bind
	// wildcard unless the user explicitly pinned an IP (the QR still
	// advertises the picked LAN IP below). This also holds when the
	// feature starts off: the dashboard toggle can enable it without a
	// restart, and a listener bound to one IP could not be reached over
	// the new P2P interface.
	if directBackend != nil && bindFlag == "" && cfg.BindIP == "" {
		bindAddr = net.JoinHostPort("0.0.0.0", itoa(cfg.Port))
		if directMgr.Enabled() {
			log.Printf("direct link on — binding all interfaces (the P2P group interface appears at runtime)")
		} else {
			log.Printf("direct link backend present on this OS — binding all interfaces so it can be enabled at runtime; advertise %s", advertise)
		}
	}
	ln, err := net.Listen("tcp", bindAddr)
	if err != nil {
		// Binding a specific interface can fail (VPN half-down); retry all.
		log.Printf("bind %s failed: %v — retrying 0.0.0.0", bindAddr, err)
		ln, err = net.Listen("tcp", net.JoinHostPort("0.0.0.0", itoa(cfg.Port)))
		if err != nil {
			return err
		}
	}

	host, _, _ := net.SplitHostPort(ln.Addr().String())
	if host == "0.0.0.0" || host == "::" || host == "" {
		if advertise != "" {
			host = advertise
		} else {
			host = "127.0.0.1"
		}
	}
	url := fmt.Sprintf("http://%s/", net.JoinHostPort(host, itoa(cfg.Port)))

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	// Session reaper: 24 h expiry enforced (PROTOCOL.md §6); the upload
	// manager rides the same tick (its TTL mirrors the session TTL).
	reapStop := make(chan struct{})
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				sm.Reap()
				srv.Uploads.Reap()
			case <-reapStop:
				return
			}
		}
	}()

	errCh := make(chan error, 1)
	go func() { errCh <- httpSrv.Serve(ln) }()

	logx.Echo("")
	logx.Echo("  ChunkDrop engine ready")
	logx.Echo("  dashboard:  %s", url)
	logx.Echo("  receive:    %s/r/#k=<session-key>", strings.TrimSuffix(url, "/"))
	logx.Echo("  upload:     %s/u/#k=<upload-key>  (make the link in the dashboard)", strings.TrimSuffix(url, "/"))
	if srv.Sync != nil {
		logx.Echo("  sync dir:   %s", srv.Sync.Dir)
	}
	if len(candidates) > 1 {
		logx.Echo("  (%d LAN interfaces seen — use --bind to pin one)", len(candidates))
	}
	logx.Echo("")

	// Desktop surface (tray icon + control window). The window is the
	// engine control surface only — the transfer dashboard stays in
	// the browser. Start failure degrades to the historical headless
	// behavior (browser opens as before).
	quitCh := make(chan struct{})
	var quitOnce sync.Once
	var app *gui.App
	if mode != gui.ModeHeadless {
		linkState := func() (string, string) {
			st := directMgr.Status()
			return st.State, st.Detail
		}
		opts := gui.Options{
			Version:      "chunkdrop engine M1",
			DashboardURL: url,
			ConfigPath:   cfgPath,
			LogFile:      filepath.Join(filepath.Dir(cfgPath), "engine.log"),
			ExePath:      exePath,
			GetGroupKey:  srv.GroupKey,
			Terminal:     terminal,
			ShowWindow:   mode == gui.ModeTrayWindow,
			GetDebug:     func() bool { return logx.Current() == logx.LevelDebug },
			SetDebug: func(on bool) error {
				lvl := logx.LevelInfo
				if on {
					lvl = logx.LevelDebug
				}
				logx.SetLevel(lvl)
				if serr := config.SaveLogLevel(cfgPath, lvl.String()); serr != nil {
					return fmt.Errorf("live, but saving engine.toml failed: %w", serr)
				}
				return nil
			},
			LinkStatus: linkState,
			OnQuit: func() {
				quitOnce.Do(func() { close(quitCh) })
			},
		}
		if srv.Sync != nil {
			opts.SyncDir = srv.Sync.Dir
		}
		gapp, gerr := gui.Start(opts)
		if gerr != nil {
			log.Printf("desktop surface unavailable (%v) — continuing without tray/window", gerr)
		} else {
			app = gapp
			if inst != nil {
				inst.SetShow(app.Show)
			}
			defer app.Close()
		}
	}

	// #4: open the dashboard in the default browser when we run in a
	// desktop session, for both terminal and double-click launches;
	// headless (SSH/service/container) just prints. --no-browser skips it
	// (servers, remote desktops, scripts).
	wantBrowser := !noBrowser && lanip.HasGUI()
	if wantBrowser {
		if err := openBrowser(url); err != nil {
			log.Printf("browser open failed (%v) — open %s manually", err, url)
		} else {
			log.Printf("opened dashboard in browser: %s", url)
		}
	}

	// Ctrl+C / SIGTERM / tray Quit: cancel sessions, exit clean (no
	// state to save — sessions are RAM-only by design).
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	select {
	case s := <-sig:
		logx.Echo("engine: %v — shutting down", s)
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-quitCh:
		logx.Echo("engine: quitting from desktop surface — shutting down")
	}
	close(reapStop)
	applier.stop()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
	return nil
}

// itoa pads/reports the port for URL building.
func itoa(p int) string {
	return fmt.Sprintf("%d", p)
}

// meshDeps is everything the mesh runtime needs that does NOT change
// on a live rekey: identity, engine config (hub/stun URLs), server
// wiring, the shared-folder state and the disk-space ledger. mode is
// the global mesh mode — it changes independently of the key (the
// dashboard's mode switch), so it is updated under the applier's lock
// right before a rebuild.
type meshDeps struct {
	cfg      config.Config
	ident    *device.Identity
	deviceID string
	name     string
	port     int
	srv      *api.Server
	act      *activity.Log
	space    diskspace.Ledger
	local    *syncmesh.Local
	handler  http.Handler
	mode     string // global mesh mode: auto | local | internet
	cfgPath  string // engine.toml, for the mode applier's persistence
}

// meshRuntime is one live mesh incarnation: the discovery service,
// the hub/tunnel pair (when configured) and the syncmesh runner —
// all keyed by one group key. Built by startMesh, torn down by stop.
type meshRuntime struct {
	disc      *discovery.Service
	hub       *hubclient.Client
	tunnelMgr *tunnel.Manager
	tunnelSrv *http.Server
	relay     *relay.Manager // step ③ fallback: mesh HTTP over the hub WSS
	relaySrv  *http.Server
	dial      *remoteDialer // per-peer transport choice (tunnel → relay)
	stopFn    func()        // extra teardown (the sync runner), chained first
}

// stop unwinds the incarnation: sync runner, hub/tunnel, discovery.
func (m *meshRuntime) stop() {
	if m.stopFn != nil {
		m.stopFn()
	}
	if m.hub != nil {
		if m.relaySrv != nil {
			_ = m.relaySrv.Close()
		}
		if m.relay != nil {
			m.relay.Close()
		}
		if m.tunnelMgr != nil {
			_ = m.tunnelSrv.Close()
			m.tunnelMgr.Close()
		}
		m.hub.Stop()
	}
	m.disc.Close()
}

// startMesh builds one mesh incarnation for a group key and starts
// it: discovery beacons go out, the hub client (re)connects, the
// syncmesh runner starts polling. Replacing the key = stop the old
// incarnation, start a new one (keyApplier.rekey).
//
// The global mesh mode (d.mode, M2 step ④ rework) shapes the mesh:
// "local" skips the hub entirely (no presence, LAN only), "internet"
// keeps only the hub routes (peerRefs skips LAN-discovered peers).
func startMesh(key string, d meshDeps) *meshRuntime {
	m := &meshRuntime{}

	// LAN discovery (#5/#7): UDP broadcast beacons authenticated by
	// an HMAC of the group key; inactive when no key is configured.
	// It stays on in every mode — announcing is passive (beacons
	// carry no traffic); the mode gates the actual mesh below.
	m.disc = discService(key, d.deviceID, d.name, d.port)
	d.srv.SetDiscovery(m.disc)
	go func() { m.disc.Run() }()

	// Hub connection (M2 step ①): online presence of the internet
	// mesh. Optional (hub_url empty = off); LAN behavior is unchanged.
	// "local" mode drops the hub entirely — the user chose the local
	// network, so no presence, no hub peers, no relay. The client
	// reconnects forever on its own with backoff.
	if d.mode != "local" && d.cfg.HubURL != "" && config.UsableKey(key) && d.ident != nil {
		m.hub = hubclient.New(d.cfg.HubURL, key, d.ident, logx.Adapter(logx.LevelInfo, "hub"))
		// Certificate pinning (M3 step A): config pins win, the
		// build-time DefaultPin (make engine HUBPIN=...) applies when
		// unset. A bad pin fails the dial loudly — never silently.
		if pins := hubclient.SplitPins(d.cfg.HubCertPin); len(pins) > 0 {
			m.hub.Pins = pins
		}
		// Hub channel policy (M3 step C): auto (default) = wss first,
		// inner-TLS fallback on dial/verify failure; forced values skip
		// the other channel entirely.
		if config.ValidHubChannel(d.cfg.HubChannel) {
			m.hub.Channel = d.cfg.HubChannel
		}
		m.hub.WSURL = d.cfg.HubWSURL
		// m.tunnelMgr is the M2 step ② WebRTC tunnel: DataChannels
		// carrying the mesh HTTP protocol to hub peers. CHUNKDROP_
		// RELAY_ONLY=1 skips it — diagnosis: force the step ③ relay
		// path to tell "hub reachable, tunnel broken" apart.
		if os.Getenv(relayOnlyEnv) == "" {
			m.tunnelMgr = tunnel.New(d.deviceID, d.cfg.StunURL, m.hub.SendSignal)
			m.tunnelMgr.Logf = logx.Adapter(logx.LevelInfo, "tunnel")
			m.hub.OnSignal = m.tunnelMgr.SignalIn
		}
		// m.relay is the M2 step ③ fallback: the same mesh HTTP over
		// the hub's own WSS, for peers the tunnel cannot reach.
		m.relay = relay.New(d.deviceID, m.hub.SendRelay)
		m.relay.Logf = logx.Adapter(logx.LevelInfo, "relay")
		m.hub.OnRelay = m.relay.Deliver
		m.hub.Start()
		// The tunnel's listener serves the same mesh handler a LAN
		// peer would hit: identical requests, different transport.
		if m.tunnelMgr != nil {
			m.tunnelSrv = &http.Server{
				Handler:           d.handler,
				ReadHeaderTimeout: 15 * time.Second,
				IdleTimeout:       2 * time.Minute,
			}
			go m.tunnelSrv.Serve(m.tunnelMgr.Listener())
		}
		// The relay listener serves the same handler the same way.
		m.relaySrv = &http.Server{
			Handler:           d.handler,
			ReadHeaderTimeout: 15 * time.Second,
			IdleTimeout:       2 * time.Minute,
		}
		go m.relaySrv.Serve(m.relay.Listener())
		// Per-peer transport choice: tunnel first, relay fallback. The
		// tunnel field must be a true nil interface when relayOnlyEnv
		// skips the tunnel — a typed-nil *Manager would pass the nil
		// check and panic on dial.
		var tunIf tunnelDialer
		if m.tunnelMgr != nil {
			tunIf = m.tunnelMgr
		}
		m.dial = &remoteDialer{tun: tunIf, rel: m.relay, logf: logx.Adapter(logx.LevelInfo, "mesh")}
		d.srv.SetHub(m.hub)
		if m.tunnelMgr != nil {
			log.Printf("hub: %s — internet mesh on", d.cfg.HubURL)
		} else {
			log.Printf("hub: %s — internet mesh on (relay only: %s is set)", d.cfg.HubURL, relayOnlyEnv)
		}
	} else {
		// No hub this incarnation (mode local / no URL / no key yet):
		// clear whatever a previous incarnation had — the Clients
		// card must not show hub devices that are no longer reachable.
		d.srv.SetHub(nil)
		if d.mode == "local" && d.cfg.HubURL != "" {
			log.Printf("mesh mode local — hub off, local network only")
		} else if d.cfg.HubURL != "" {
			log.Printf("hub: %s configured but unavailable (no group key yet) — internet mesh off", d.cfg.HubURL)
		}
	}

	// Shared-folder auto-transfer (#6): only when a key is configured
	// (the mesh is group-key gated — syncmesh never trusts strangers).
	if config.UsableKey(key) && d.local != nil {
		pullRates := ratemeter.New(ratemeter.DefaultWindow)
		puller := &syncmesh.Puller{
			GroupKey: key,
			Logf:     logx.Adapter(logx.LevelInfo, "sync"),
			Act:      d.act,
			Space:    d.space,
			Rates:    pullRates, // Clients card's download column
		}
		d.srv.DownloadRates = pullRates
		runner := &syncmesh.Runner{
			Local:    d.local,
			Puller:   puller,
			GroupKey: key,
			Peers:    func() []syncmesh.PeerRef { return peerRefs(m, d) },
			Logf:     logx.Adapter(logx.LevelInfo, "sync"),
			Act:      d.act,
		}
		syncStop := make(chan struct{})
		go runner.Run(syncStop)
		prev := m.stopFn
		m.stopFn = func() {
			close(syncStop)
			if prev != nil {
				prev()
			}
		}
	}
	return m
}

// peerRefs builds the syncmesh peer list: LAN beacons first (the
// local route always wins), then hub devices join over the tunnel
// or, when the tunnel cannot connect, the hub relay — both carry the
// same mesh HTTP.
//
// The global mesh mode (M2 step ④ rework) filters the list:
// "internet" skips LAN-discovered peers entirely (interact via the
// global internet, not the local network); "local" has no hub client
// at all (startMesh dropped it), so the second half is naturally
// empty.
// Beacons carry the persistent device ID, the same string the hub
// presence uses — the join is exact.
func peerRefs(m *meshRuntime, d meshDeps) []syncmesh.PeerRef {
	var out []syncmesh.PeerRef
	if d.mode != "internet" {
		for _, mem := range m.disc.Table().List() {
			if mem.ID == m.disc.Self().ID {
				continue
			}
			out = append(out, syncmesh.PeerRef{
				Host:     net.JoinHostPort(mem.IP, fmt.Sprintf("%d", mem.Port)),
				EngineID: mem.ID,
				Name:     mem.Name,
			})
		}
	}
	if m.hub != nil && m.dial != nil {
		// Auto/local: a peer both LAN-visible and hub-present already
		// has the direct route — no second (tunnel) ref. Internet: the
		// LAN half was skipped, so every hub presence gets its route.
		lanSeen := map[string]bool{}
		if d.mode != "internet" {
			for _, p := range out {
				lanSeen[p.EngineID] = true
			}
		}
		for _, dev := range m.hub.Status().Devices {
			if dev.ID == m.disc.Self().ID || dev.ID == d.deviceID || lanSeen[dev.ID] {
				continue
			}
			out = append(out, syncmesh.PeerRef{
				Host:     tunnel.HostFor(dev.ID),
				EngineID: dev.ID,
				Name:     dev.Name,
				Client:   m.dial.HTTPClient(dev.ID),
			})
		}
	}
	return out
}

// relayOnlyEnv forces the hub relay (step ③) and skips the WebRTC
// tunnel entirely — diagnosis: it answers "does the hub path work"
// without touching the NAT question. Empty/unset = normal tunnel-first
// routing.
const relayOnlyEnv = "CHUNKDROP_RELAY_ONLY"

// remoteDialer picks the transport for one internet peer: the WebRTC
// DataChannel tunnel first (P2P — the hub sees nothing), then the
// hub WSS relay when the tunnel cannot connect (M2 step ③). A failed
// tunnel dial cools the peer down for tunnelCooldown, so a hostile
// NAT cannot put a doomed ICE attempt in front of every request; the
// tunnel retries after the cooldown, or immediately once its PC
// reports connected again. Clients are cached per peer: transport
// pooling (idle conns) must survive the sync runner's periodic
// peerRefs rebuilds.
//
// The global mesh mode (M2 step ④ rework) decides WHICH peers are in
// the mesh, not how each dial works: "internet" peers always want the
// hub routes (tunnel → relay), "local" peers are plain LAN HTTP —
// both handled by their own transports, so the dialer itself has
// nothing to steer.
type remoteDialer struct {
	tun  tunnelDialer // nil = relay-only (relayOnlyEnv set)
	rel  relayDialer
	logf func(format string, args ...any)

	mu       sync.Mutex
	cooldown map[string]time.Time
	clients  map[string]*http.Client
}

// tunnelDialer is the tunnel's dial surface (satisfied by
// *tunnel.Manager; faked in tests).
type tunnelDialer interface {
	Dial(ctx context.Context, peer string) (net.Conn, error)
	PeerConnected(peer string) bool
}

// relayDialer is the relay's dial surface (satisfied by
// *relay.Manager; faked in tests).
type relayDialer interface {
	Dial(ctx context.Context, peer string) (net.Conn, error)
}

// tunnelCooldown is how long a failed tunnel dial is not retried.
const tunnelCooldown = 60 * time.Second

// tunnelDialTimeout mirrors the tunnel's own first-connect budget:
// ensure PC + SDP + DTLS/SCTP + channel open.
const tunnelDialTimeout = 25 * time.Second

// HTTPClient returns the cached client for one tunnel/relay peer.
func (d *remoteDialer) HTTPClient(peer string) *http.Client {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.clients == nil {
		d.clients = map[string]*http.Client{}
	}
	if c, ok := d.clients[peer]; ok {
		return c
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			// addr is tunnel.HostFor(peer) — nothing here does DNS.
			if got, err := tunnel.PeerFromHost(addr); err != nil || got != peer {
				return nil, fmt.Errorf("mesh: dial for %q, client serves %q", addr, peer)
			}
			return d.dialPeer(ctx, peer)
		},
		MaxConnsPerHost:       2, // announcement + chunk stream headroom
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       0, // keep-alive conns live as long as the mesh
		ResponseHeaderTimeout: 30 * time.Second,
	}
	c := &http.Client{Transport: tr, Timeout: 120 * time.Second}
	d.clients[peer] = c
	return c
}

// dialPeer opens one connection to an internet peer: tunnel first,
// hub relay on tunnel failure (with the cooldown in between).
func (d *remoteDialer) dialPeer(ctx context.Context, peer string) (net.Conn, error) {
	if d.tun != nil && d.tunnelUsable(peer) {
		dctx, cancel := context.WithTimeout(ctx, tunnelDialTimeout)
		conn, err := d.tun.Dial(dctx, peer)
		cancel()
		if err == nil {
			return conn, nil
		}
		d.logf("tunnel dial to %.12s… failed (%v) — hub relay takes over", peer, err)
		d.setCooldown(peer)
	}
	return d.rel.Dial(ctx, peer)
}

// tunnelUsable reports whether a tunnel dial is worth attempting:
// outside the cooldown, or whenever the PC is (again) connected.
func (d *remoteDialer) tunnelUsable(peer string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cooldown == nil {
		return true
	}
	at, cooled := d.cooldown[peer]
	if !cooled || time.Since(at) >= tunnelCooldown {
		return true
	}
	return d.tun.PeerConnected(peer)
}

// setCooldown records a failed tunnel dial (and prunes old entries).
func (d *remoteDialer) setCooldown(peer string) {
	d.mu.Lock()
	if d.cooldown == nil {
		d.cooldown = map[string]time.Time{}
	}
	for p, at := range d.cooldown {
		if time.Since(at) > 2*tunnelCooldown {
			delete(d.cooldown, p)
		}
	}
	d.cooldown[peer] = time.Now()
	d.mu.Unlock()
}

// keySaveDelay is the engine.toml write window: the mesh rekeys the
// moment a key is submitted (instant apply), but the config write is
// deferred — correcting a typo inside the window saves only once, with
// the final value. The apply itself never waits.
const keySaveDelay = 20 * time.Second

// keyApplier applies dashboard-submitted group keys: the mesh rekeys
// immediately on submit (Stage), and the engine.toml write follows
// after keySaveDelay with the latest value (comments and other
// settings preserved via config.SaveGroupKey). Exactly one mesh
// incarnation is alive at a time; the engine shuts it down on exit.
// The mesh mode applier (modeApplier) reuses it: the mode change is
// the same stop-and-rebuild, with the current key.
type keyApplier struct {
	cfgPath string
	deps    meshDeps

	mu      sync.Mutex
	key     string      // current group key ("" until the first rekey)
	pending string      // latest applied key not yet saved to engine.toml
	timer   *time.Timer // fires once to save the pending key
	cur     *meshRuntime
}

// Stage applies a submitted key now (mesh rekey) and (re)arms the
// engine.toml save. Called from the HTTP handler (POST /api/key) —
// the rekey runs before the response goes out, so the dashboard sees
// the new mesh immediately.
func (k *keyApplier) Stage(key string) {
	if os.Getenv(config.DefaultGroupKeyEnv) != "" {
		log.Printf("note: %s is set — it overrides engine.toml on the next restart",
			config.DefaultGroupKeyEnv)
	}
	k.rekey(key)
	k.mu.Lock()
	k.pending = key
	if k.timer != nil {
		k.timer.Stop()
	}
	k.timer = time.AfterFunc(keySaveDelay, func() { k.save(key) })
	k.mu.Unlock()
	log.Printf("dashboard: group key applied — mesh rekeyed; engine.toml updated in ~%ds",
		int(keySaveDelay.Seconds()))
}

// save persists the pending key if it is still the latest one (a
// newer Stage re-arms the timer and takes over). Runs off the lock;
// only the pending check/clear is guarded.
func (k *keyApplier) save(key string) {
	k.mu.Lock()
	latest := k.pending
	k.mu.Unlock()
	if latest != key {
		return
	}
	if err := config.SaveGroupKey(k.cfgPath, latest); err != nil {
		log.Printf("group key persist failed: %v (applied live anyway — a restart will revert it)", err)
		return
	}
	k.mu.Lock()
	if k.pending == key {
		k.pending = ""
	}
	k.mu.Unlock()
}

// rekey swaps the mesh incarnation under the lock (also the initial
// build; cur == nil then).
func (k *keyApplier) rekey(key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.deps.srv.SetGroupKey(key)
	if k.cur != nil {
		k.cur.stop()
	}
	k.key = key
	k.cur = startMesh(key, k.deps)
}

// Rebuild stops and rebuilds the mesh for the CURRENT key, running
// prep under the applier's lock first — the mode applier uses it to
// make d.mode visible to the fresh incarnation (a plain write outside
// the lock could race a concurrent key rekey).
func (k *keyApplier) Rebuild(prep func()) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if prep != nil {
		prep()
	}
	if k.cur != nil {
		k.cur.stop()
	}
	k.cur = startMesh(k.key, k.deps)
}

// stop tears the current incarnation down (engine shutdown) and
// flushes an unsaved pending key so a submit right before exit still
// survives the restart.
func (k *keyApplier) stop() {
	k.mu.Lock()
	if k.timer != nil {
		k.timer.Stop()
	}
	pending := k.pending
	k.pending = ""
	if k.cur != nil {
		k.cur.stop()
		k.cur = nil
	}
	k.mu.Unlock()
	if pending != "" {
		if err := config.SaveGroupKey(k.cfgPath, pending); err != nil {
			log.Printf("group key persist failed on shutdown: %v", err)
		}
	}
}

// modeSaveDelay debounces the engine.toml write behind a mode switch:
// the mesh rebuild is instant, the config write follows once the
// clicking settles (same shape as the key applier's deferred save).
const modeSaveDelay = 2 * time.Second

// modeApplier applies the dashboard's GLOBAL mesh mode (M2 step ④
// rework): one switch for how this engine interacts with all peers.
// The mesh rebuilds immediately under the key applier's lock (the new
// incarnation sees the new mode), engine.toml's mesh_mode follows
// after a short debounce so the choice survives a restart. The mode
// is engine-wide state — it deliberately outlives the RAM-only key
// path and rekeys.
type modeApplier struct {
	cfgPath string
	keys    *keyApplier
	deps    *meshDeps // the keyApplier's own deps, mutated under its lock
	srv     *api.Server

	mu      sync.Mutex
	pending string      // latest applied mode not yet saved to engine.toml
	timer   *time.Timer // fires once to save the pending mode
}

// Apply switches the global mode: rebuild the mesh for it now, persist
// the toml line shortly after. Called from the HTTP handler
// (POST /api/mode) — the rebuild runs before the response goes out, so
// the dashboard polls see the new mesh immediately.
func (a *modeApplier) Apply(mode string) error {
	a.keys.Rebuild(func() { a.deps.mode = mode })
	a.srv.SetMeshMode(mode)
	a.mu.Lock()
	a.pending = mode
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timer = time.AfterFunc(modeSaveDelay, func() { a.save(mode) })
	a.mu.Unlock()
	log.Printf("dashboard: mesh mode → %s (mesh rebuilt; engine.toml updated in ~%ds)",
		mode, int(modeSaveDelay.Seconds()))
	return nil
}

// save persists the pending mode if it is still the latest one.
func (a *modeApplier) save(mode string) {
	a.mu.Lock()
	latest := a.pending
	a.mu.Unlock()
	if latest != mode {
		return
	}
	if err := config.SaveMeshMode(a.cfgPath, latest); err != nil {
		log.Printf("mesh mode persist failed: %v (applied live anyway — a restart will revert it)", err)
		return
	}
	a.mu.Lock()
	if a.pending == mode {
		a.pending = ""
	}
	a.mu.Unlock()
}

// directSaveDelay debounces the engine.toml write behind a Direct-link
// toggle: the manager flips instantly, the config write follows once
// the clicking settles (same shape as the mesh-mode applier).
const directSaveDelay = 2 * time.Second

// directApplier applies the dashboard's Direct-link toggle (feature
// D): flip the manager now, persist engine.toml's wifi_direct line
// shortly after so the choice survives a restart.
type directApplier struct {
	cfgPath string
	mgr     *direct.Manager

	mu      sync.Mutex
	pending string      // latest applied mode not yet saved to engine.toml
	timer   *time.Timer // fires once to save the pending mode
}

// Apply flips the manager for the new mode and schedules the persist.
// Called from the HTTP handler (POST /api/direct) — the toggle itself
// applies before the response goes out (enabled is current; the link
// state transitions follow within a tick via the Run loop, since the
// enabling probe must never run inside the handler). Dashboard polls
// then see the transitions.
func (a *directApplier) Apply(mode string) error {
	a.mgr.SetEnabled(mode != config.WiFiDirectOff)
	a.mu.Lock()
	a.pending = mode
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timer = time.AfterFunc(directSaveDelay, func() { a.save(mode) })
	a.mu.Unlock()
	log.Printf("dashboard: direct link → %s (engine.toml updated in ~%ds)",
		mode, int(directSaveDelay.Seconds()))
	return nil
}

// save persists the pending mode if it is still the latest one.
func (a *directApplier) save(mode string) {
	a.mu.Lock()
	latest := a.pending
	a.mu.Unlock()
	if latest != mode {
		return
	}
	if err := config.SaveWiFiDirect(a.cfgPath, latest); err != nil {
		log.Printf("direct link persist failed: %v (applied live anyway — a restart will revert it)", err)
		return
	}
	a.mu.Lock()
	if a.pending == mode {
		a.pending = ""
	}
	a.mu.Unlock()
}

// pickerAdapters adapts internal/picker to the api.Picker interface.
type pickerAdapters struct{}

func (pickerAdapters) PickFiles() ([]string, error)  { return picker.Files() }
func (pickerAdapters) PickFolder() ([]string, error) { return picker.Folder() }

// discService builds the discovery service (#5/#7). The fallback for
// a keyless engine or a failed UDP bind is a real, initialized,
// inactive service (NewService with an empty key) — NOT a zero value:
// the syncmesh goroutine calls Self/Table unconditionally, and a
// zero-value Service would nil-panic there (two engines on one
// machine is the normal second-instance case: the second bind fails).
// The device ID comes from the persistent identity — beacons carry
// it, so the LAN identity always matches the hub identity (M2).
func discService(key, id, name string, port int) *discovery.Service {
	if !config.UsableKey(key) {
		return inactiveDisc(id, name, port)
	}
	s, err := discovery.NewService(key, id, name, port)
	if err != nil {
		log.Printf("discovery unavailable: %v (sync + peers panel off)", err)
		return inactiveDisc(id, name, port)
	}
	return s
}

// inactiveDisc builds the safe no-op service (no socket bound, empty
// peer table). NewService with an empty group key never fails: it
// returns before touching the network.
func inactiveDisc(id, name string, port int) *discovery.Service {
	s, err := discovery.NewService("", id, name, port)
	if err != nil {
		// Unreachable (empty key returns early), but never nil-deref.
		return nil
	}
	return s
}
