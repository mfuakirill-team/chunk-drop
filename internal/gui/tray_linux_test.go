//go:build linux

package gui

import (
	"strings"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
)

type fakeWatcher struct {
	registered string
}

func (w *fakeWatcher) RegisterStatusNotifierItem(s string) *dbus.Error {
	w.registered = s
	return nil
}

// TestTrayDBusSurface exercises the real session-bus export (wire
// signatures, properties, dbusmenu layout, click event). It needs a
// session bus (run under dbus-run-session) and skips otherwise.
func TestTrayDBusSurface(t *testing.T) {
	if _, err := newSessionConn(); err != nil {
		t.Skipf("no session bus: %v", err)
	}
	watchConn, err := newSessionConn()
	if err != nil {
		t.Skipf("no session bus: %v", err)
	}
	defer watchConn.Close()
	reply, err := watchConn.RequestName("org.kde.StatusNotifierWatcher", dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		t.Skipf("could not own watcher name: %v (%v)", err, reply)
	}
	watcher := &fakeWatcher{}
	if err := watchConn.Export(watcher, "/StatusNotifierWatcher", "org.kde.StatusNotifierWatcher"); err != nil {
		t.Fatal(err)
	}

	quit := make(chan struct{})
	opts := Options{
		Version:      "test",
		DashboardURL: "http://192.168.1.5:8090/",
		OnQuit:       func() { close(quit) },
	}
	win := &x11Window{opts: &opts, cmdCh: make(chan func(), 8), done: make(chan struct{})}
	tray, err := startTray(&opts, win)
	if err != nil {
		t.Fatalf("startTray: %v", err)
	}
	defer tray.close()
	if watcher.registered != tray.busName {
		t.Fatalf("watcher registered %q, want %q", watcher.registered, tray.busName)
	}

	client, err := newSessionConn()
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	obj := client.Object(tray.busName, sniPath)

	// Introspection must expose the SNI interface plus Properties.
	var xml string
	if err := obj.Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&xml); err != nil {
		t.Fatalf("introspect SNI: %v", err)
	}
	if !strings.Contains(xml, `interface name="org.kde.StatusNotifierItem"`) {
		t.Fatalf("SNI interface missing:\n%s", xml)
	}

	var props map[string]dbus.Variant
	if err := obj.Call("org.freedesktop.DBus.Properties.GetAll", 0, sniIface).Store(&props); err != nil {
		t.Fatalf("GetAll: %v", err)
	}
	if got := dbus.SignatureOf([]sniIcon{}).String(); got != "a(iiay)" {
		t.Fatalf("server IconPixmap signature = %s, want a(iiay)", got)
	}
	if got := dbus.SignatureOf(sniToolTip{}).String(); got != "(sa(iiay)ss)" {
		t.Fatalf("server ToolTip signature = %s, want (sa(iiay)ss)", got)
	}
	var icons []sniIcon
	if err := props["IconPixmap"].Store(&icons); err != nil || len(icons) != 1 || icons[0].Width != 64 {
		t.Fatalf("IconPixmap store: %v (icons %+v)", err, icons)
	}
	if got := props["WindowId"].Signature().String(); got != "i" {
		t.Fatalf("WindowId signature = %s, want i", got)
	}
	var wid int32
	if err := props["WindowId"].Store(&wid); err != nil || wid != 0 {
		t.Fatalf("WindowId store: %v (%d)", err, wid)
	}
	var menu dbus.ObjectPath
	if err := props["Menu"].Store(&menu); err != nil || menu != menuPath {
		t.Fatalf("Menu store: %v (%v)", err, menu)
	}
	var tip sniToolTip
	if err := props["ToolTip"].Store(&tip); err != nil {
		t.Fatalf("ToolTip store: %v", err)
	}
	if !strings.Contains(tip.Title, "192.168.1.5") {
		t.Fatalf("tooltip title = %q, want dashboard URL", tip.Title)
	}

	// dbusmenu layout: wire signature must be (ia{sv}av), labels present.
	menuObj := client.Object(tray.busName, menuPath)
	var revision uint32
	var layout menuLayout
	if err := menuObj.Call(menuIface+".GetLayout", 0, int32(0), int32(-1), []string{}).Store(&revision, &layout); err != nil {
		t.Fatalf("GetLayout: %v", err)
	}
	if revision != 1 || layout.ID != 0 || len(layout.Children) != 5 {
		t.Fatalf("unexpected layout (rev %d): %+v", revision, layout)
	}
	seen := map[string]bool{}
	for _, child := range layout.Children {
		var lay menuLayout
		if err := child.Store(&lay); err != nil {
			t.Fatalf("child store: %v", err)
		}
		var label string
		if err := lay.Properties["label"].Store(&label); err != nil {
			t.Fatalf("label store: %v", err)
		}
		seen[label] = true
	}
	for _, want := range []string{"Open window", "Open dashboard", "Open sync folder", "Open config folder", "Quit"} {
		if !seen[want] {
			t.Fatalf("menu label %q missing (have %v)", want, seen)
		}
	}

	// Cinnamon requests only type/children-display in GetLayout, then
	// fetches labels via GetGroupProperties (wire type a(ia{sv})).
	var groups []menuGroupProps
	if err := menuObj.Call(menuIface+".GetGroupProperties", 0,
		[]int32{menuOpenWindow, menuQuit}, []string{"label", "enabled"}).
		Store(&groups); err != nil {
		t.Fatalf("GetGroupProperties: %v", err)
	}
	if len(groups) != 2 {
		t.Fatalf("GetGroupProperties returned %d groups, want 2", len(groups))
	}
	var gotLabel string
	if err := groups[1].Properties["label"].Store(&gotLabel); err != nil || gotLabel != "Quit" {
		t.Fatalf("Quit label = %q, %v", gotLabel, err)
	}
	if err := menuObj.Call(menuIface+".GetLayout", 0, int32(0), int32(-1),
		[]string{"type", "children-display"}).Store(&revision, &layout); err != nil {
		t.Fatalf("GetLayout filtered: %v", err)
	}

	// Opening the menu must ask the host to fetch a fresh layout.
	var needUpdate bool
	if err := menuObj.Call(menuIface+".AboutToShow", 0, int32(0)).Store(&needUpdate); err != nil {
		t.Fatalf("AboutToShow: %v", err)
	}
	if !needUpdate {
		t.Fatal("AboutToShow reported no update; first right-click can show an empty menu")
	}

	var xmlMenu string
	if err := menuObj.Call("org.freedesktop.DBus.Introspectable.Introspect", 0).Store(&xmlMenu); err != nil {
		t.Fatalf("introspect menu: %v", err)
	}
	if !strings.Contains(xmlMenu, `(ia{sv}av)`) {
		t.Fatalf("menu introspection lacks layout struct type:\n%s", xmlMenu)
	}

	// Activate raises the window (posts to the UI command channel).
	if err := obj.Call(sniIface+".Activate", 0, int32(10), int32(20)).Err; err != nil {
		t.Fatalf("Activate: %v", err)
	}
	select {
	case fn := <-win.cmdCh:
		if fn == nil {
			t.Fatal("nil UI command")
		}
	case <-time.After(time.Second):
		t.Fatal("Activate did not post Show to the UI loop")
	}

	// libdbusmenu delivers clicks in batches through EventGroup; the UI
	// loop must receive the action and the reply must contain one error
	// code per event.
	type menuEvent struct {
		ID      int32
		EventID string
		Data    dbus.Variant
		Time    uint32
	}
	var idErrors []int32
	err = menuObj.Call(menuIface+".EventGroup", 0, []menuEvent{
		{ID: menuOpenDashboard, EventID: "clicked", Data: dbus.MakeVariant("")},
	}).Store(&idErrors)
	if err != nil {
		t.Fatalf("EventGroup: %v", err)
	}
	if len(idErrors) != 1 || idErrors[0] != 0 {
		t.Fatalf("EventGroup idErrors = %v, want [0]", idErrors)
	}
	select {
	case fn := <-win.cmdCh:
		if fn == nil {
			t.Fatal("nil UI command from EventGroup")
		}
	case <-time.After(time.Second):
		t.Fatal("EventGroup click did not post action to the UI loop")
	}

	// Clicking Quit fires OnQuit.
	if err := menuObj.Call(menuIface+".Event", 0, int32(menuQuit), "clicked", dbus.MakeVariant(""), uint32(0)).Err; err != nil {
		t.Fatalf("Event: %v", err)
	}
	select {
	case <-quit:
	case <-time.After(time.Second):
		t.Fatal("Quit menu event did not invoke OnQuit")
	}
}
