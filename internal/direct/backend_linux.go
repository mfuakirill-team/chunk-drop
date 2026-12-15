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
//
// Robustness: every D-Bus call and helper process is bounded (a wedged
// wpa_supplicant or DHCP client must never stall teardown or the
// signal loop forever), and address bring-up runs off the signal loop
// so GroupFinished/re-find stay responsive while DHCP is attempted.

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

// D-Bus call bounds. Normal calls are sub-millisecond; these caps only
// stop a wedged daemon from hanging the manager.
const (
	dbusCallTimeout = 5 * time.Second
	joinCallTimeout = 12 * time.Second
)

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
	pctx, cancel := context.WithTimeout(ctx, dbusCallTimeout)
	err = conn.BusObject().CallWithContext(pctx, "org.freedesktop.DBus.GetNameOwner", 0, dbusBusName).Store(&owner)
	cancel()
	if err != nil {
		return false, "wpa_supplicant is not running on the system bus (install wpasupplicant; the engine user needs the netdev group)"
	}
	ifPaths, err := supplicantIfaces(ctx, conn)
	if err != nil || len(ifPaths) == 0 {
		return false, "wpa_supplicant manages no Wi-Fi interfaces (Wi-Fi driver down? rfkill?)"
	}
	// The P2PDeviceConfig property only exists when wpa_supplicant was
	// built with CONFIG_P2P and the interface is P2P-capable. Reading
	// it is side-effect free and catches the remaining cheap gate.
	ifc := conn.Object(dbusBusName, ifPaths[0])
	var cfg map[string]dbus.Variant
	if err := getProp(ctx, ifc, p2pIface+".P2PDeviceConfig", &cfg); err != nil {
		return false, fmt.Sprintf("wpa_supplicant P2P unavailable or permission denied (need CONFIG_P2P and the netdev group): %v", err)
	}
	return true, ""
}

// supplicantIfaces lists the Wi-Fi interfaces wpa_supplicant manages.
func supplicantIfaces(ctx context.Context, conn *dbus.Conn) ([]dbus.ObjectPath, error) {
	sup := conn.Object(dbusBusName, dbus.ObjectPath(dbusObjPath))
	var paths []dbus.ObjectPath
	// The Interfaces property lives on the root object itself.
	if err := getProp(ctx, sup, dbusBusName+".Interfaces", &paths); err != nil {
		return nil, fmt.Errorf("wpa_supplicant.Interfaces: %w", err)
	}
	return paths, nil
}

// getProp reads a D-Bus property with a bounded context (godbus's
// Object.StoreProperty uses context.Background() and can block forever
// on a wedged bus).
func getProp(ctx context.Context, obj dbus.BusObject, propPath string, out any) error {
	iface, prop, err := splitProp(propPath)
	if err != nil {
		return err
	}
	pctx, cancel := context.WithTimeout(ctx, dbusCallTimeout)
	defer cancel()
	return obj.CallWithContext(pctx, "org.freedesktop.DBus.Properties.Get", 0, iface, prop).Store(out)
}

// setProp writes a D-Bus property with the same bounded context.
func setProp(ctx context.Context, obj dbus.BusObject, propPath string, v any) error {
	iface, prop, err := splitProp(propPath)
	if err != nil {
		return err
	}
	variant, ok := v.(dbus.Variant)
	if !ok {
		variant = dbus.MakeVariant(v)
	}
	pctx, cancel := context.WithTimeout(ctx, dbusCallTimeout)
	defer cancel()
	return obj.CallWithContext(pctx, "org.freedesktop.DBus.Properties.Set", 0, iface, prop, variant).Err
}

func splitProp(propPath string) (iface, prop string, err error) {
	idx := strings.LastIndex(propPath, ".")
	if idx <= 0 || idx+1 == len(propPath) {
		return "", "", fmt.Errorf("dbus: invalid property %q", propPath)
	}
	return propPath[:idx], propPath[idx+1:], nil
}

// callMethod invokes a D-Bus method with a bounded timeout derived from
// ctx. All backend radio calls go through this: a wedged bus produces an
// honest error instead of an indefinite hang.
func callMethod(ctx context.Context, obj dbus.BusObject, timeout time.Duration, method string, args ...any) error {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return obj.CallWithContext(cctx, method, 0, args...).Err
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
	ifPaths, err := supplicantIfaces(ctx, conn)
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

	// Advertise the arbitration marker as our P2P device name so the
	// peer can recognize us and reach the same GO/client conclusion.
	// The name is the "DeviceName" KEY of the P2PDeviceConfig dict
	// property (a{sv}, read-write on Interface.P2PDevice) — there is
	// no device-name property of its own in wpa_supplicant's D-Bus
	// API. Needs the netdev group (property Set is polkit-gated).
	const cfgProp = p2pIface + ".P2PDeviceConfig"
	var p2pCfg map[string]dbus.Variant
	if err := getProp(ctx, ifc, cfgProp, &p2pCfg); err != nil {
		return fmt.Errorf("read P2P device config: %w (wpa_supplicant built without P2P support?)", err)
	}
	if p2pCfg == nil {
		p2pCfg = map[string]dbus.Variant{}
	}
	p2pCfg["DeviceName"] = dbus.MakeVariant(self.Marker(true))
	if err := setProp(ctx, ifc, cfgProp, p2pCfg); err != nil {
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
	ch := make(chan *dbus.Signal, 32)
	conn.Signal(ch)
	var matched []dbus.ObjectPath
	sigPaths := map[dbus.ObjectPath]bool{}
	radioTouched := false
	var arbCancel context.CancelFunc
	defer func() {
		if arbCancel != nil {
			arbCancel()
		}
		conn.RemoveSignal(ch)
		// Drop only the match rules we actually registered — every
		// Link session adds one per interface, and a partial failure
		// must not leak the earlier ones daemon-side.
		for _, p := range matched {
			rctx, cancel := context.WithTimeout(context.Background(), teardownTimeout)
			_ = conn.RemoveMatchSignalContext(rctx,
				dbus.WithMatchObjectPath(p),
				dbus.WithMatchInterface(p2pIface),
			)
			cancel()
		}
		// Clear the backend's stored handles if they still point at
		// this session (an external Down may already have taken them).
		b.mu.Lock()
		if b.conn == conn && b.ifPath == ifPath {
			b.conn, b.ifPath = nil, ""
		}
		b.mu.Unlock()
		if !radioTouched {
			return
		}
		// Tear down with the LOCAL handles, not b.conn: an external
		// Down (stopLink) may have run and nil'd them mid-flight while
		// this loop still sent one more Find — the local teardown is
		// what guarantees the radio is quiet when Link returns. Both
		// calls are bounded so a dead bus cannot hang shutdown.
		tctx, cancel := context.WithTimeout(context.Background(), teardownTimeout)
		_ = ifc.CallWithContext(tctx, p2pIface+".Disconnect", 0).Err
		cancel()
		tctx, cancel = context.WithTimeout(context.Background(), teardownTimeout)
		_ = ifc.CallWithContext(tctx, p2pIface+".StopFind", 0).Err
		cancel()
	}()
	for _, p := range ifPaths {
		mctx, cancel := context.WithTimeout(ctx, dbusCallTimeout)
		err := conn.AddMatchSignalContext(mctx,
			dbus.WithMatchObjectPath(p),
			dbus.WithMatchInterface(p2pIface),
		)
		cancel()
		if err != nil {
			return fmt.Errorf("subscribe P2P signals: %w", err)
		}
		matched = append(matched, p)
		sigPaths[p] = true
	}

	b.mu.Lock()
	b.conn, b.ifPath = conn, ifPath
	b.mu.Unlock()

	// P2P methods (Find/StopFind/Connect/Disconnect/GroupAdd) live on
	// the Interface.P2PDevice D-Bus interface — calling them with the
	// bare Interface name gets wpa_supplicant's UnknownMethod before
	// any P2P logic runs (the dispatcher matches method AND interface).
	// The handlers forward to the P2P management interface internally,
	// so the object we call on does not matter — only the interface
	// name does.
	radioTouched = true
	if err := callMethod(ctx, ifc, dbusCallTimeout, p2pIface+".Find", map[string]dbus.Variant{}); err != nil {
		return fmt.Errorf("P2P find: %w (wpa_supplicant built without P2P? CONFIG_P2P)", err)
	}

	// Address bring-up for a formed group runs in a goroutine (DHCP can
	// take up to dhcpTimeout); results come back through a channel so
	// the signal loop can drop stale work when the group ends or a new
	// GroupStarted supersedes it.
	type groupResult struct {
		seq           int
		state, detail string
		iface         string
		ok            bool
	}
	groupResults := make(chan groupResult, 1)
	var groupCancel context.CancelFunc
	var groupSeq int
	inGroup := false
	defer func() {
		if groupCancel != nil {
			groupCancel()
		}
	}()

	// Peer arbitration (D-Bus property reads + Connect/GroupAdd) runs
	// off the signal loop so a slow peer or a 12 s Connect round trip
	// cannot block GroupStarted/GroupFinished processing. At most one
	// arbitration runs at a time; it is canceled as soon as group
	// state changes or the link stops. The done message carries a
	// generation so a late send from a canceled worker cannot clear a
	// newer worker's busy flag.
	type arbResult struct{ gen int }
	arbDone := make(chan arbResult, 8)
	arbGen, arbBusy := 0, false
	cancelArb := func() {
		if arbCancel != nil {
			arbCancel()
			arbCancel = nil
		}
		arbBusy = false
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
			// While a group is active, do not restart discovery: the
			// group is already formed and re-arbitration would just
			// re-trigger GroupAdd/Connect against our own group.
			if inGroup {
				for p := range attempted {
					if time.Since(attempted[p]) > joinCooldown {
						delete(attempted, p)
					}
				}
				continue
			}
			// Re-round discovery: stop + start Find so peers that
			// became group owners in the meantime are re-seen.
			_ = callMethod(ctx, ifc, dbusCallTimeout, p2pIface+".StopFind")
			if err := callMethod(ctx, ifc, dbusCallTimeout, p2pIface+".Find", map[string]dbus.Variant{}); err != nil {
				return fmt.Errorf("P2P re-find: %w", err)
			}
			for p := range attempted {
				if time.Since(attempted[p]) > joinCooldown {
					delete(attempted, p)
				}
			}
		case res := <-arbDone:
			if res.gen == arbGen {
				arbBusy = false
				arbCancel = nil
			}
		case res := <-groupResults:
			if !res.ok || res.seq != groupSeq || ctx.Err() != nil {
				continue // stale bring-up (group ended or superseded)
			}
			onState(res.state, res.detail)
			if res.iface != "" {
				onIface(res.iface)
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
				if inGroup || arbBusy {
					continue
				}
				if len(sig.Body) == 0 {
					continue
				}
				peerPath, isPath := sig.Body[0].(dbus.ObjectPath)
				if !isPath {
					continue
				}
				if last, seen := attempted[peerPath]; seen && time.Since(last) < joinCooldown {
					continue
				}
				attempted[peerPath] = time.Now()
				arbGen++
				gen := arbGen
				actx, acancel := context.WithCancel(ctx)
				arbCancel = acancel
				arbBusy = true
				peer := peerPath
				go func() {
					defer acancel()
					b.arbitrate(actx, conn, ifc, peer, self, onState)
					select {
					case arbDone <- arbResult{gen: gen}:
					case <-ctx.Done():
					}
				}()
			case strings.HasSuffix(sig.Name, ".GroupStarted"):
				cancelArb()
				if groupCancel != nil {
					groupCancel()
				}
				gctx, gcancel := context.WithCancel(ctx)
				groupCancel = gcancel
				groupSeq++
				seq := groupSeq
				inGroup = true
				sigCopy := *sig
				go func() {
					defer gcancel()
					state, detail, iface, ok := bringUpGroup(gctx, conn, &sigCopy)
					select {
					case groupResults <- groupResult{seq: seq, state: state, detail: detail, iface: iface, ok: ok}:
					case <-gctx.Done():
					case <-ctx.Done():
					}
				}()
			case strings.HasSuffix(sig.Name, ".GroupFinished"):
				// Our client left (we were GO) or our group owner
				// dropped us: back to searching, resume discovery.
				cancelArb()
				if groupCancel != nil {
					groupCancel()
					groupCancel = nil
				}
				groupSeq++ // invalidate any in-flight bring-up result
				inGroup = false
				onState(StateSearching, "group ended — searching again")
				attempted = map[dbus.ObjectPath]time.Time{}
				_ = callMethod(ctx, ifc, dbusCallTimeout, p2pIface+".StopFind")
				_ = callMethod(ctx, ifc, dbusCallTimeout, p2pIface+".Find", map[string]dbus.Variant{})
			}
		}
	}
}

// arbitrate reads a discovered peer's marker and acts on the decision
// table (package comment): peer cannot join → join it; both can join
// → smaller id8 becomes GO, the other joins. Every D-Bus access is
// bounded (read properties share one short timeout, Connect/GroupAdd
// have their own), so a silent peer/bus cannot stall the loop forever.
func (b *linuxBackend) arbitrate(ctx context.Context, conn *dbus.Conn, ifc dbus.BusObject, peerPath dbus.ObjectPath, self Self, onState func(string, string)) {
	peerID8, peerCanJoin, ok := readPeerMarker(ctx, conn, peerPath)
	if !ok || ctx.Err() != nil {
		return // not a ChunkDrop engine (or canceled) — ignore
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
		if err := callMethod(ctx, ifc, dbusCallTimeout, p2pIface+".GroupAdd", map[string]dbus.Variant{
			"persistent": dbus.MakeVariant(false),
		}); err != nil {
			if ctx.Err() == nil {
				onState(StateSearching, fmt.Sprintf("becoming group owner failed: %v — retrying", err))
			}
			return
		}
		if ctx.Err() != nil {
			return
		}
		_ = callMethod(ctx, ifc, dbusCallTimeout, p2pIface+".StopFind")
		onState(StateSearching, "advertising as group owner (smaller device ID) — waiting for "+peerID8)
		return
	}
	// Peer's ID is smaller → the peer becomes GO; join when it appears.
	b.join(ctx, ifc, peerPath, onState, "joining group owner "+peerID8)
}

// readPeerMarker reads the peer's ChunkDrop marker from the properties
// wpa_supplicant exposes. The marker may ride the device name (Linux
// peers), the WFD subelements ("IEs", a flat byte array), or WPS
// vendor extensions (Windows peers — their name is the machine name).
func readPeerMarker(ctx context.Context, conn *dbus.Conn, peerPath dbus.ObjectPath) (id8 string, canJoin, ok bool) {
	// One short deadline covers all property reads for this peer.
	pctx, cancel := context.WithTimeout(ctx, dbusCallTimeout)
	defer cancel()
	peer := conn.Object(dbusBusName, peerPath)
	var name string
	if err := getProp(pctx, peer, peerIface+".DeviceName", &name); err == nil {
		if id8, canJoin, ok := ParseMarker(name); ok {
			return id8, canJoin, true
		}
	}
	// Peer.VSIE is `ay`: raw unrecognized vendor-specific IEs from the
	// discovery frame — this is where wpa_supplicant puts Windows'
	// WinRT WiFiDirectInformationElement (OUI 50:6F:9A), carrying the
	// marker bytes.
	var vsie []byte
	if err := getProp(pctx, peer, peerIface+".VSIE", &vsie); err == nil {
		if id8, canJoin, ok := ParseMarker(string(vsie)); ok {
			return id8, canJoin, true
		}
	}
	// Peer.IEs is `ay` (flat bytes; wpa_supplicant currently fills it
	// with WFD subelements only, but scanning it is cheap and future-
	// proof).
	var ies []byte
	if err := getProp(pctx, peer, peerIface+".IEs", &ies); err == nil {
		if id8, canJoin, ok := ParseMarker(string(ies)); ok {
			return id8, canJoin, true
		}
	}
	// Peer.VendorExtension is `aay` (WPS vendor extension payloads).
	var vendor [][]byte
	if err := getProp(pctx, peer, peerIface+".VendorExtension", &vendor); err == nil {
		if id8, canJoin, ok := ParseMarkerIEs(vendor); ok {
			return id8, canJoin, true
		}
	}
	return "", false, false
}

// join attempts to join the peer's existing group (PBC push button,
// join: true = associate to an already-operating group). The result
// arrives asynchronously as GroupStarted (role "client"). The Connect
// round trip has its own bounded timeout so a wedged bus cannot stall
// the signal loop.
func (b *linuxBackend) join(ctx context.Context, ifc dbus.BusObject, peerPath dbus.ObjectPath, onState func(string, string), what string) {
	if ctx.Err() != nil {
		return
	}
	onState(StateSearching, what+"…")
	// Argument keys are wpa's own lowercase names ("wps_method", not
	// "method"); peer is the Peer object path, join=true associates to
	// the peer's already-operating group.
	jctx, cancel := context.WithTimeout(ctx, joinCallTimeout)
	defer cancel()
	err := ifc.CallWithContext(jctx, p2pIface+".Connect", 0, map[string]dbus.Variant{
		"peer":       dbus.MakeVariant(peerPath),
		"persistent": dbus.MakeVariant(false),
		"wps_method": dbus.MakeVariant("pbc"),
		"join":       dbus.MakeVariant(true),
	}).Err
	if err != nil {
		if ctx.Err() != nil {
			return // link stopping — no stale detail
		}
		onState(StateSearching, fmt.Sprintf("%s failed: %v — will retry", what, err))
	}
}

// bringUpGroup handles a formed P2P group: resolves the group interface
// name, brings it up with an IPv4, and returns the state report for the
// Link loop to apply (on the loop goroutine, so stale results can be
// dropped by generation). role is "GO" or "client"; the dict's
// "interface_object" is the object path of the interface the group runs
// on (the GroupStarted signal creates a NEW interface for the group,
// e.g. p2p-wlan0-0 — its Ifname property is the kernel interface name
// we need).
func bringUpGroup(ctx context.Context, conn *dbus.Conn, sig *dbus.Signal) (state, detail, iface string, ok bool) {
	if len(sig.Body) == 0 {
		return "", "", "", false
	}
	dict, isDict := sig.Body[0].(map[string]dbus.Variant)
	if !isDict {
		return "", "", "", false
	}
	role, _ := dict["role"].Value().(string)
	ifObjPath, isPath := dict["interface_object"].Value().(dbus.ObjectPath)
	if !isPath || ifObjPath == "" {
		return "", "", "", false
	}
	state, roleDetail := StateClient, "joined the peer's group"
	if role == "GO" {
		state, roleDetail = StateGroupOwner, "group owner — client joined"
	}

	ifObj := conn.Object(dbusBusName, ifObjPath)
	var ifname string
	if err := getProp(ctx, ifObj, ifIface+".Ifname", &ifname); err != nil || ifname == "" {
		return state, roleDetail + " (group interface name unknown)", "", true
	}

	if detail := bringUpIP(ctx, ifname, role != "GO"); detail != "" {
		// The radio link IS up; the mesh cannot use it yet — keep the
		// state honest with the actionable reason.
		return state, roleDetail + ", but " + detail, "", true
	}
	return state, roleDetail, ifname, true
}

// bringUpIP gets the group interface an IPv4. joiner=true means we
// joined a peer's group: try DHCP first (a Windows group owner runs
// its own server), else fall back to IPv4 link-local. Group owners
// (Linux ones) get IPv4LL directly — both sides converge on the same
// scheme without a negotiation. ctx bounds the DHCP attempt and every
// helper process so canceling the link stops DHCP/IPv4LL work promptly.
func bringUpIP(ctx context.Context, ifname string, joiner bool) string {
	if hasV4(ctx, ifname) {
		return "" // already addressed (e.g. by the group setup itself)
	}
	if joiner {
		dctx, cancel := context.WithTimeout(ctx, dhcpTimeout)
		defer cancel()
		for _, tool := range []string{"dhcpcd", "dhclient"} {
			path, err := exec.LookPath(tool)
			if err != nil {
				continue
			}
			var args []string
			if tool == "dhcpcd" {
				// -1 = one-shot (do not leave a daemon behind),
				// -t 8 = bound the wait; -4 = IPv4 only.
				args = []string{"-4", "-1", "-t", "8", ifname}
			} else {
				args = []string{"-4", "-1", "-timeout", "8", ifname}
			}
			cmd := exec.CommandContext(dctx, path, args...)
			_ = cmd.Run()
			if hasV4(ctx, ifname) {
				return ""
			}
			if dctx.Err() != nil {
				break
			}
		}
	}
	if ctx.Err() != nil {
		return "address bring-up canceled"
	}
	addr := ipv4ll()
	up := exec.CommandContext(ctx, "ip", "link", "set", "dev", ifname, "up")
	if err := up.Run(); err != nil {
		if ctx.Err() != nil {
			return "address bring-up canceled"
		}
		return fmt.Sprintf("could not bring up %s: %v — needs CAP_NET_ADMIN (setcap 'cap_net_admin=ep' on the engine binary or run as root)", ifname, err)
	}
	add := exec.CommandContext(ctx, "ip", "addr", "add", addr+"/16", "dev", ifname)
	out, err := add.CombinedOutput()
	if err != nil {
		if hasV4(ctx, ifname) {
			return "" // raced with something that already addressed it
		}
		if ctx.Err() != nil {
			return "address bring-up canceled"
		}
		lowOut := strings.ToLower(string(out))
		if strings.Contains(lowOut, "file exists") || strings.Contains(lowOut, "already assigned") || strings.Contains(lowOut, "address already") {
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
func hasV4(ctx context.Context, ifname string) bool {
	out, err := exec.CommandContext(ctx, "ip", "-4", "addr", "show", "dev", ifname).Output()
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
// nothing is held or the bus is gone. Calls are bounded so a wedged
// wpa_supplicant cannot hang the manager's reconciliation loop.
func (b *linuxBackend) Down() error {
	b.mu.Lock()
	conn, ifPath, had := b.conn, b.ifPath, b.ifPath != ""
	b.conn, b.ifPath = nil, ""
	b.mu.Unlock()
	if conn == nil || !had {
		return nil
	}
	ifc := conn.Object(dbusBusName, ifPath)
	tctx, cancel := context.WithTimeout(context.Background(), teardownTimeout)
	_ = ifc.CallWithContext(tctx, p2pIface+".Disconnect", 0).Err
	cancel()
	tctx, cancel = context.WithTimeout(context.Background(), teardownTimeout)
	_ = ifc.CallWithContext(tctx, p2pIface+".StopFind", 0).Err
	cancel()
	return nil
}
