//go:build linux

// Linux direct-link backend: WiFi Direct (P2P) via wpa_supplicant's
// D-Bus API (fi.w1.wpa_supplicant1).
//
// Shape of the flow (all discovered dynamically — errors surface as
// honest state details, never as radio-breaking assumptions):
//
//   - the engine advertises the ChunkDrop marker as its P2P device
//     name (WPS DeviceName, ≤32 chars — "ChunkDrop-<id8>-C" = 20);
//   - arbitration runs here: on discovering a peer we read ITS marker
//     and either join it (peer cannot join → it must be the group
//     owner) or become the group owner ourselves (smaller device ID,
//     both can join);
//   - GroupStarted carries the group's object path + role; the group
//     interface (e.g. p2p-wlan0-0) gets an IPv4: DHCP first when we
//     joined a Windows group owner (Windows runs its own DHCP), IPv4
//     link-local otherwise (Linux group owners run no DHCP server).
//
// Privileges: talking to wpa_supplicant over the system bus requires
// the netdev group (or root); bringing the group interface up and
// assigning an address needs CAP_NET_ADMIN — the engine binary is
// normally `setcap cap_net_admin=ep` (see docs/USAGE.md "Direct
// link"). Probe checks the cheap parts and reports precise details;
// the expensive checks fail into actionable detail strings at link
// time.

package direct

import (
	"context"
	"fmt"
	"math/rand"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// D-Bus constants for wpa_supplicant (stable public API).
const (
	dbusBusName = "fi.w1.wpa_supplicant1"
	dbusObjPath = "/fi/w1/wpa_supplicant1"

	// Object interfaces — wpa_supplicant hangs EVERYTHING off the
	// interface object paths: methods on fi.w1.wpa_supplicant1.Interface,
	// P2P device properties on ...Interface.P2PDevice (same path).
	ifIface   = dbusBusName + ".Interface"
	p2pIface  = ifIface + ".P2PDevice"
	peerIface = dbusBusName + ".Peer"
)

// scanInterval re-runs P2P discovery to catch group owners that came
// up while we were already scanning (DeviceFound fires once per peer
// per discovery round; a peer that became group owner later must be
// re-seen).
const scanInterval = 15 * time.Second

// joinCooldown stops hammering a peer that could not be joined yet
// (e.g. it had not become group owner at the moment we tried).
const joinCooldown = 20 * time.Second

// dhcpTimeout bounds a DHCP attempt on a joined group interface.
const dhcpTimeout = 12 * time.Second

type linuxBackend struct {
	mu     sync.Mutex
	busy   bool // one Link at a time (a hung D-Bus call must not stack up)
	conn   *dbus.Conn
	ifPath dbus.ObjectPath
}

// NewBackend builds the OS backend for this platform (nil = none).
func NewBackend() Backend { return &linuxBackend{} }

func (b *linuxBackend) Name() string { return "wpa_supplicant" }

// CanJoin: wpa_supplicant can both own a group and join one.
func (b *linuxBackend) CanJoin() bool { return true }

func (b *linuxBackend) Probe(ctx context.Context) (bool, string) {
	if _, err := exec.LookPath("ip"); err != nil {
		return false, "no `ip` binary in PATH — needed to bring up the P2P interface (iproute2)"
	}
	conn, err := dbus.SystemBus()
	if err != nil {
		return false, fmt.Sprintf("system D-Bus unreachable: %v — is dbus running?", err)
	}
	var owner string
	if err := conn.BusObject().Call("org.freedesktop.DBus.GetNameOwner", 0, dbusBusName).Store(&owner); err != nil {
		return false, "wpa_supplicant is not running on the system bus (install wpasupplicant; the engine user needs the netdev group)"
	}
	ifPaths, err := supplicantIfaces(conn)
	if err != nil || len(ifPaths) == 0 {
		return false, "wpa_supplicant manages no Wi-Fi interfaces (Wi-Fi driver down? rfkill?)"
	}
	return true, ""
}

// supplicantIfaces lists the Wi-Fi interfaces wpa_supplicant manages.
func supplicantIfaces(conn *dbus.Conn) ([]dbus.ObjectPath, error) {
	sup := conn.Object(dbusBusName, dbus.ObjectPath(dbusObjPath))
	var paths []dbus.ObjectPath
	// The Interfaces property lives on the root object itself.
	if err := sup.StoreProperty(dbusBusName+".Interfaces", &paths); err != nil {
		return nil, fmt.Errorf("wpa_supplicant.Interfaces: %w", err)
	}
	return paths, nil
}

func (b *linuxBackend) Link(ctx context.Context, self Self, onState func(string, string), onIface func(string)) error {
	// Single-flight: a previous Link blocked on a slow D-Bus call
	// must not let a retry stack a second concurrent flow.
	b.mu.Lock()
	if b.busy {
		b.mu.Unlock()
		return fmt.Errorf("link already in progress")
	}
	b.busy = true
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.busy = false
		b.mu.Unlock()
	}()

	onState(StateSearching, "")
	conn, err := dbus.SystemBus()
	if err != nil {
		return fmt.Errorf("system D-Bus: %w (wpa_supplicant not running? netdev group missing?)", err)
	}
	ifPaths, err := supplicantIfaces(conn)
	if err != nil {
		return fmt.Errorf("wpa_supplicant unreachable: %w", err)
	}
	if len(ifPaths) == 0 {
		return fmt.Errorf("wpa_supplicant manages no Wi-Fi interfaces")
	}
	ifPath := ifPaths[0]
	if len(ifPaths) > 1 {
		onState(StateSearching, fmt.Sprintf("using the first Wi-Fi interface of %d", len(ifPaths)))
	}
	ifc := conn.Object(dbusBusName, ifPath)

	b.mu.Lock()
	b.conn, b.ifPath = conn, ifPath
	b.mu.Unlock()

	// Advertise the arbitration marker as our P2P device name so the
	// peer can recognize us and reach the same GO/client conclusion.
	// The name is the "DeviceName" KEY of the P2PDeviceConfig dict
	// property (a{sv}, read-write on Interface.P2PDevice) — there is
	// no device-name property of its own in wpa_supplicant's D-Bus
	// API. Needs the netdev group (property Set is polkit-gated).
	const cfgProp = p2pIface + ".P2PDeviceConfig"
	cfgv, err := ifc.GetProperty(cfgProp)
	if err != nil {
		return fmt.Errorf("read P2P device config: %w (wpa_supplicant built without P2P support?)", err)
	}
	var p2pCfg map[string]dbus.Variant
	if err := cfgv.Store(&p2pCfg); err != nil {
		return fmt.Errorf("read P2P device config: %w", err)
	}
	if p2pCfg == nil {
		p2pCfg = map[string]dbus.Variant{}
	}
	p2pCfg["DeviceName"] = dbus.MakeVariant(self.Marker(true))
	if err := ifc.SetProperty(cfgProp, p2pCfg); err != nil {
		return fmt.Errorf("set P2P device name: %w (netdev group missing? wpa_supplicant without P2P support?)", err)
	}

	// Signal subscription: the P2P machinery (DeviceFound, GroupStarted,
	// GroupFinished) is announced on the fi.w1.wpa_supplicant1.Interface.
	// P2PDevice D-Bus interface — and the EMITTING object is the parent
	// radio interface, which is NOT always the object we operate on
	// (wpa_supplicant ≥2.10 creates a separate p2p-dev-<ifname>
	// management interface when the driver supports it, and its parent
	// is the real radio). Subscribe on every interface wpa_supplicant
	// registered so the emitting object is always covered.
	ch := make(chan *dbus.Signal, 16)
	sigPaths := map[dbus.ObjectPath]bool{}
	for _, p := range ifPaths {
		sigPaths[p] = true
		if err := conn.AddMatchSignal(
			dbus.WithMatchObjectPath(p),
			dbus.WithMatchInterface(p2pIface),
		); err != nil {
			return fmt.Errorf("subscribe P2P signals: %w", err)
		}
	}
	conn.Signal(ch)
	defer func() {
		conn.RemoveSignal(ch)
		// Also drop the bus match rules — every Link session adds one
		// per interface, and restarts would otherwise accumulate them
		// daemon-side.
		for _, p := range ifPaths {
			_ = conn.RemoveMatchSignal(
				dbus.WithMatchObjectPath(p),
				dbus.WithMatchInterface(p2pIface),
			)
		}
		// Tear down with the LOCAL handles, not b.conn: an external
		// Down (stopLink) may have run and nil'd them mid-flight while
		// this loop still sent one more Find — the local teardown is
		// what guarantees the radio is quiet when Link returns.
		_ = ifc.Call(p2pIface+".Disconnect", 0).Err
		_ = ifc.Call(p2pIface+".StopFind", 0).Err
		b.Down() // idempotent: also clears the backend's stored handles
	}()

	// P2P methods (Find/StopFind/Connect/Disconnect/GroupAdd) live on
	// the Interface.P2PDevice D-Bus interface — calling them with the
	// bare Interface name gets wpa_supplicant's UnknownMethod before
	// any P2P logic runs (the dispatcher matches method AND interface).
	// The handlers forward to the P2P management interface internally,
	// so the object we call on does not matter — only the interface
	// name does.
	if err := ifc.Call(p2pIface+".Find", 0, map[string]dbus.Variant{}).Err; err != nil {
		return fmt.Errorf("P2P find: %w (wpa_supplicant built without P2P? CONFIG_P2P)", err)
	}

	// Join attempts per peer, with a cooldown so a peer that is not
	// (yet) a group owner is retried instead of forgotten.
	attempted := map[dbus.ObjectPath]time.Time{}
	scan := time.NewTicker(scanInterval)
	defer scan.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-scan.C:
			if ctx.Err() != nil {
				return nil // canceled during teardown — no more radio work
			}
			// Re-round discovery: stop + start Find so peers that
			// became group owners in the meantime are re-seen.
			_ = ifc.Call(p2pIface+".StopFind", 0).Err
			if err := ifc.Call(p2pIface+".Find", 0, map[string]dbus.Variant{}).Err; err != nil {
				return fmt.Errorf("P2P re-find: %w", err)
			}
			for p := range attempted {
				if time.Since(attempted[p]) > joinCooldown {
					delete(attempted, p)
				}
			}
		case sig, ok := <-ch:
			if !ok {
				return fmt.Errorf("P2P signal channel closed (bus disconnect)")
			}
			if ctx.Err() != nil {
				return nil // canceled during teardown — no more radio work
			}
			if !sigPaths[sig.Path] {
				continue
			}
			switch {
			case strings.HasSuffix(sig.Name, ".DeviceFound"):
				if len(sig.Body) == 0 {
					continue
				}
				peerPath, isPath := sig.Body[0].(dbus.ObjectPath)
				if !isPath || attempted[peerPath].After(time.Now().Add(-joinCooldown)) {
					continue
				}
				attempted[peerPath] = time.Now()
				b.arbitrate(ctx, conn, ifc, peerPath, self, onState)
			case strings.HasSuffix(sig.Name, ".GroupStarted"):
				b.groupStarted(ctx, conn, sig, onState, onIface)
			case strings.HasSuffix(sig.Name, ".GroupFinished"):
				// Our client left (we were GO) or our group owner
				// dropped us: back to searching, resume discovery.
				onState(StateSearching, "group ended — searching again")
				attempted = map[dbus.ObjectPath]time.Time{}
				_ = ifc.Call(p2pIface+".Find", 0, map[string]dbus.Variant{}).Err
			}
		}
	}
}

// arbitrate reads a discovered peer's marker and acts on the decision
// table (package comment): peer cannot join → join it; both can join
// → smaller id8 becomes GO, the other joins. Never blocks the signal
// loop for long: failures surface as state details and the cooldown
// retries.
func (b *linuxBackend) arbitrate(ctx context.Context, conn *dbus.Conn, ifc dbus.BusObject, peerPath dbus.ObjectPath, self Self, onState func(string, string)) {
	peer := conn.Object(dbusBusName, peerPath)
	var name string
	_ = peer.StoreProperty(peerIface+".DeviceName", &name)
	var ies [][]byte
	_ = peer.StoreProperty(peerIface+".IEs", &ies)
	// The marker may ride the device name (Linux peers) or an
	// information element (Windows peers — their name is the machine
	// name).
	peerID8, peerCanJoin, ok := ParseMarker(name)
	if !ok {
		peerID8, peerCanJoin, ok = ParseMarkerIEs(ies)
	}
	if !ok {
		return // not a ChunkDrop engine — ignore
	}

	if !peerCanJoin {
		// Windows-style advertise-only peer: it is (or will become)
		// the group owner; join it.
		b.join(ctx, ifc, peerPath, onState, "joining advertise-only peer "+peerID8)
		return
	}
	if self.ID8() < peerID8 {
		// Both can join and our ID is smaller → we become GO. The
		// peer keeps scanning and joins once it sees our group.
		if err := ifc.Call(p2pIface+".GroupAdd", 0, map[string]dbus.Variant{
			"persistent": dbus.MakeVariant(false),
		}).Err; err != nil {
			onState(StateSearching, fmt.Sprintf("becoming group owner failed: %v — retrying", err))
			return
		}
		_ = ifc.Call(p2pIface+".StopFind", 0).Err
		onState(StateSearching, "advertising as group owner (smaller device ID) — waiting for "+peerID8)
		return
	}
	// Peer's ID is smaller → the peer becomes GO; join when it appears.
	b.join(ctx, ifc, peerPath, onState, "joining group owner "+peerID8)
}

// join attempts to join the peer's existing group (PBC push button,
// join: true = associate to an already-operating group). The result
// arrives asynchronously as GroupStarted (role "client"). ctx bounds
// the Connect round trip so a wedged bus cannot stall the signal loop.
func (b *linuxBackend) join(ctx context.Context, ifc dbus.BusObject, peerPath dbus.ObjectPath, onState func(string, string), what string) {
	onState(StateSearching, what+"…")
	// Argument keys are wpa's own lowercase names ("wps_method", not
	// "method"); peer is the Peer object path, join=true associates to
	// the peer's already-operating group.
	err := ifc.CallWithContext(ctx, p2pIface+".Connect", 0, map[string]dbus.Variant{
		"peer":       dbus.MakeVariant(peerPath),
		"persistent": dbus.MakeVariant(false),
		"wps_method": dbus.MakeVariant("pbc"),
		"join":       dbus.MakeVariant(true),
	}).Err
	if err != nil {
		onState(StateSearching, fmt.Sprintf("%s failed: %v — will retry", what, err))
	}
}

// groupStarted handles a formed P2P group: report the role state and
// bring the group interface onto the mesh (up + IPv4). role is "GO"
// or "client"; the dict's "interface_object" is the object path of the
// interface the group runs on (the GroupStarted signal creates a NEW
// interface for the group, e.g. p2p-wlan0-0 — its Ifname property is
// the kernel interface name we need). ctx bounds the address bring-up
// (DHCP especially).
func (b *linuxBackend) groupStarted(ctx context.Context, conn *dbus.Conn, sig *dbus.Signal, onState func(string, string), onIface func(string)) {
	if len(sig.Body) == 0 {
		return
	}
	dict, isDict := sig.Body[0].(map[string]dbus.Variant)
	if !isDict {
		return
	}
	role, _ := dict["role"].Value().(string)
	ifObjPath, isPath := dict["interface_object"].Value().(dbus.ObjectPath)
	if !isPath {
		return
	}
	state, roleDetail := StateClient, "joined the peer's group"
	if role == "GO" {
		state, roleDetail = StateGroupOwner, "group owner — client joined"
	}

	ifObj := conn.Object(dbusBusName, ifObjPath)
	var ifname string
	_ = ifObj.StoreProperty(ifIface+".Ifname", &ifname)
	if ifname == "" {
		onState(state, roleDetail+" (group interface name unknown)")
		return
	}

	if detail := bringUpIP(ctx, ifname, role != "GO"); detail != "" {
		// The radio link IS up; the mesh cannot use it yet — keep the
		// state honest with the actionable reason.
		onState(state, roleDetail+", but "+detail)
		return
	}
	onState(state, roleDetail)
	onIface(ifname)
}

// bringUpIP gets the group interface an IPv4. joiner=true means we
// joined a peer's group: try DHCP first (a Windows group owner runs
// its own server), else fall back to IPv4 link-local. Group owners
// (Linux ones) get IPv4LL directly — both sides converge on the same
// scheme without a negotiation. ctx bounds the DHCP attempt so a
// silent network cannot stall the signal loop.
func bringUpIP(ctx context.Context, ifname string, joiner bool) string {
	if hasV4(ifname) {
		return "" // already addressed (e.g. by the group setup itself)
	}
	if joiner {
		dctx, cancel := context.WithTimeout(ctx, dhcpTimeout)
		defer cancel()
		for _, tool := range []string{"dhcpcd", "dhclient"} {
			if _, err := exec.LookPath(tool); err != nil {
				continue
			}
			cmd := exec.CommandContext(dctx, tool, ifname)
			if tool == "dhclient" {
				cmd.Args = append([]string{tool, "-1", "-timeout", "8"}, cmd.Args[1:]...)
			}
			_ = cmd.Run()
			if hasV4(ifname) {
				return ""
			}
		}
	}
	addr := ipv4ll()
	up := exec.Command("ip", "link", "set", "dev", ifname, "up")
	if err := up.Run(); err != nil {
		return fmt.Sprintf("could not bring up %s: %v — needs CAP_NET_ADMIN (setcap 'cap_net_admin=ep' on the engine binary or run as root)", ifname, err)
	}
	add := exec.Command("ip", "addr", "add", addr+"/16", "dev", ifname)
	out, err := add.CombinedOutput()
	if err != nil {
		if hasV4(ifname) {
			return "" // raced with something that already addressed it
		}
		if strings.Contains(string(out), "File exists") {
			// RFC3927 address conflict: the peer picked the same one.
			// Not a privilege problem — the retry picks a fresh random
			// address.
			return fmt.Sprintf("IPv4LL address conflict on %s (%s in use) — a fresh address is picked on retry", ifname, addr)
		}
		return fmt.Sprintf("could not assign %s to %s: %v — needs CAP_NET_ADMIN (setcap 'cap_net_admin=ep' on the engine binary or run as root)", addr, ifname, err)
	}
	return ""
}

// hasV4 reports whether the interface has ANY IPv4 address (via `ip` —
// net.InterfaceByName + Addrs works too but `ip` is already a Probe
// requirement and stays consistent with what we set).
func hasV4(ifname string) bool {
	out, err := exec.Command("ip", "-4", "addr", "show", "dev", ifname).Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), "inet ")
}

// ipv4ll picks a random RFC3927 link-local address (169.254.1.0 …
// 169.254.254.255). Collisions are rare on 2-device links; the peer
// addresses itself the same way and `ip addr add` fails loudly on a
// genuine conflict.
func ipv4ll() string {
	return fmt.Sprintf("169.254.%d.%d", 1+rand.Intn(254), 1+rand.Intn(254))
}

// Down tears down whatever Link left on the radio: the P2P group
// (Disconnect) and any discovery (StopFind). Idempotent — safe when
// nothing is held or the bus is gone.
func (b *linuxBackend) Down() error {
	b.mu.Lock()
	conn, ifPath, had := b.conn, b.ifPath, b.ifPath != ""
	b.conn, b.ifPath = nil, ""
	b.mu.Unlock()
	if conn == nil || !had {
		return nil
	}
	ifc := conn.Object(dbusBusName, ifPath)
	_ = ifc.Call(p2pIface+".Disconnect", 0).Err
	_ = ifc.Call(p2pIface+".StopFind", 0).Err
	return nil
}
