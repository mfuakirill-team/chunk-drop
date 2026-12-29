//go:build linux

package gui

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"os"

	"github.com/godbus/dbus/v5"
	"github.com/godbus/dbus/v5/prop"
)

const (
	sniPath   = dbus.ObjectPath("/StatusNotifierItem")
	sniIface  = "org.kde.StatusNotifierItem"
	menuPath  = dbus.ObjectPath("/MenuBar")
	menuIface = "com.canonical.dbusmenu"

	menuOpenWindow    = 1
	menuOpenDashboard = 2
	menuOpenSync      = 3
	menuOpenConfig    = 4
	menuQuit          = 5
)

type menuItem struct {
	id    int32
	label string
}

var trayMenuItems = []menuItem{
	{menuOpenWindow, "Open window"},
	{menuOpenDashboard, "Open dashboard"},
	{menuOpenSync, "Open sync folder"},
	{menuOpenConfig, "Open config folder"},
	{menuQuit, "Quit"},
}

// sniIcon is the (iiay) StatusNotifierItem pixmap struct: ARGB32 in
// network byte order.
type sniIcon struct {
	Width  int32
	Height int32
	Pixels []byte
}

// sniToolTip is the (sa(iiay)ss) ToolTip property struct.
type sniToolTip struct {
	IconName    string
	IconPixmap  []sniIcon
	Title       string
	Description string
}

type introspectableXML string

func (x introspectableXML) Introspect() (string, *dbus.Error) { return string(x), nil }

const sniIntrospectXML = `<node>
  <interface name="org.freedesktop.DBus.Properties">
    <method name="Get">
      <arg name="interface_name" type="s" direction="in"/>
      <arg name="property_name" type="s" direction="in"/>
      <arg name="value" type="v" direction="out"/>
    </method>
    <method name="GetAll">
      <arg name="interface_name" type="s" direction="in"/>
      <arg name="properties" type="a{sv}" direction="out"/>
    </method>
    <method name="Set">
      <arg name="interface_name" type="s" direction="in"/>
      <arg name="property_name" type="s" direction="in"/>
      <arg name="value" type="v" direction="in"/>
    </method>
  </interface>
  <interface name="org.kde.StatusNotifierItem">
    <property name="Category" type="s" access="read"/>
    <property name="Id" type="s" access="read"/>
    <property name="Title" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="WindowId" type="i" access="read"/>
    <property name="IconThemePath" type="s" access="read"/>
    <property name="Menu" type="o" access="read"/>
    <property name="ItemIsMenu" type="b" access="read"/>
    <property name="IconName" type="s" access="read"/>
    <property name="IconPixmap" type="a(iiay)" access="read"/>
    <property name="OverlayIconName" type="s" access="read"/>
    <property name="OverlayIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionIconName" type="s" access="read"/>
    <property name="AttentionIconPixmap" type="a(iiay)" access="read"/>
    <property name="AttentionMovieName" type="s" access="read"/>
    <property name="ToolTip" type="(sa(iiay)ss)" access="read"/>
    <method name="ContextMenu">
      <arg name="x" type="i" direction="in"/>
      <arg name="y" type="i" direction="in"/>
    </method>
    <method name="Activate">
      <arg name="x" type="i" direction="in"/>
      <arg name="y" type="i" direction="in"/>
    </method>
    <method name="SecondaryActivate">
      <arg name="x" type="i" direction="in"/>
      <arg name="y" type="i" direction="in"/>
    </method>
    <method name="Scroll">
      <arg name="delta" type="i" direction="in"/>
      <arg name="orientation" type="s" direction="in"/>
    </method>
  </interface>
</node>`

const menuIntrospectXML = `<node>
  <interface name="org.freedesktop.DBus.Properties">
    <method name="Get">
      <arg name="interface_name" type="s" direction="in"/>
      <arg name="property_name" type="s" direction="in"/>
      <arg name="value" type="v" direction="out"/>
    </method>
    <method name="GetAll">
      <arg name="interface_name" type="s" direction="in"/>
      <arg name="properties" type="a{sv}" direction="out"/>
    </method>
    <method name="Set">
      <arg name="interface_name" type="s" direction="in"/>
      <arg name="property_name" type="s" direction="in"/>
      <arg name="value" type="v" direction="in"/>
    </method>
  </interface>
  <interface name="com.canonical.dbusmenu">
    <property name="Version" type="u" access="read"/>
    <property name="TextDirection" type="s" access="read"/>
    <property name="Status" type="s" access="read"/>
    <property name="IconThemePath" type="as" access="read"/>
    <method name="GetLayout">
      <arg name="parentId" type="i" direction="in"/>
      <arg name="recursionDepth" type="i" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="revision" type="u" direction="out"/>
      <arg name="layout" type="(ia{sv}av)" direction="out"/>
    </method>
    <method name="GetGroupProperties">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="propertyNames" type="as" direction="in"/>
      <arg name="properties" type="a(ia{sv})" direction="out"/>
    </method>
    <method name="GetProperty">
      <arg name="id" type="i" direction="in"/>
      <arg name="name" type="s" direction="in"/>
      <arg name="value" type="v" direction="out"/>
    </method>
    <method name="Event">
      <arg name="id" type="i" direction="in"/>
      <arg name="eventId" type="s" direction="in"/>
      <arg name="data" type="v" direction="in"/>
      <arg name="timestamp" type="u" direction="in"/>
    </method>
    <method name="EventGroup">
      <arg name="events" type="a(isvu)" direction="in"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <method name="AboutToShow">
      <arg name="id" type="i" direction="in"/>
      <arg name="needUpdate" type="b" direction="out"/>
    </method>
    <method name="AboutToShowGroup">
      <arg name="ids" type="ai" direction="in"/>
      <arg name="updatesNeeded" type="ai" direction="out"/>
      <arg name="idErrors" type="ai" direction="out"/>
    </method>
    <signal name="LayoutUpdated">
      <arg name="revision" type="u"/>
      <arg name="parent" type="i"/>
    </signal>
    <signal name="ItemsPropertiesUpdated">
      <arg name="updatedProps" type="a(ia{sv})"/>
      <arg name="removedProps" type="a(ias)"/>
    </signal>
  </interface>
</node>`

type sniItem struct{ tray *linuxTray }

func (s *sniItem) Activate(x, y int32) *dbus.Error {
	s.tray.window.Show()
	return nil
}

func (s *sniItem) SecondaryActivate(x, y int32) *dbus.Error {
	s.tray.window.Show()
	return nil
}

func (s *sniItem) ContextMenu(x, y int32) *dbus.Error { return nil }

func (s *sniItem) Scroll(delta int32, orientation string) *dbus.Error { return nil }

// menuLayout is the dbusmenu (ia{sv}av) layout struct.
type menuLayout struct {
	ID         int32
	Properties map[string]dbus.Variant
	Children   []dbus.Variant
}

type menuExport struct{ tray *linuxTray }

func (m *menuExport) filter(props map[string]dbus.Variant, names []string) map[string]dbus.Variant {
	if len(names) == 0 {
		return props
	}
	out := make(map[string]dbus.Variant, len(names))
	for _, n := range names {
		if v, ok := props[n]; ok {
			out[n] = v
		}
	}
	return out
}

func (m *menuExport) propsFor(id int32) (map[string]dbus.Variant, bool) {
	if id == 0 {
		return map[string]dbus.Variant{"children-display": dbus.MakeVariant("submenu")}, true
	}
	for _, it := range trayMenuItems {
		if it.id == id {
			return map[string]dbus.Variant{
				"label":   dbus.MakeVariant(it.label),
				"enabled": dbus.MakeVariant(true),
				"visible": dbus.MakeVariant(true),
				"type":    dbus.MakeVariant("standard"),
			}, true
		}
	}
	return nil, false
}

func (m *menuExport) layoutFor(id int32, depth int32, names []string) (menuLayout, bool) {
	props, ok := m.propsFor(id)
	if !ok {
		return menuLayout{}, false
	}
	lay := menuLayout{ID: id, Properties: m.filter(props, names), Children: []dbus.Variant{}}
	if id == 0 {
		for _, it := range trayMenuItems {
			childProps, _ := m.propsFor(it.id)
			lay.Children = append(lay.Children, dbus.MakeVariant(menuLayout{
				ID:         it.id,
				Properties: m.filter(childProps, names),
				Children:   []dbus.Variant{},
			}))
		}
	}
	return lay, true
}

func (m *menuExport) GetLayout(parentID int32, recursionDepth int32, propertyNames []string) (uint32, menuLayout, *dbus.Error) {
	lay, ok := m.layoutFor(parentID, recursionDepth, propertyNames)
	if !ok {
		return 0, menuLayout{}, dbus.MakeFailedError(fmt.Errorf("unknown menu item %d", parentID))
	}
	return 1, lay, nil
}

// menuGroupProps is one entry of GetGroupProperties' a(ia{sv}) result.
type menuGroupProps struct {
	ID         int32
	Properties map[string]dbus.Variant
}

func (m *menuExport) GetGroupProperties(ids []int32, propertyNames []string) ([]menuGroupProps, *dbus.Error) {
	out := make([]menuGroupProps, 0, len(ids))
	if len(ids) == 0 {
		ids = []int32{0}
		for _, it := range trayMenuItems {
			ids = append(ids, it.id)
		}
	}
	for _, id := range ids {
		if props, ok := m.propsFor(id); ok {
			out = append(out, menuGroupProps{ID: id, Properties: m.filter(props, propertyNames)})
		}
	}
	return out, nil
}

func (m *menuExport) GetProperty(id int32, name string) (dbus.Variant, *dbus.Error) {
	props, ok := m.propsFor(id)
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown menu item %d", id))
	}
	v, ok := props[name]
	if !ok {
		return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown property %q", name))
	}
	return v, nil
}

func (m *menuExport) handleEvent(id int32, eventID string) {
	if eventID == "clicked" {
		m.tray.onMenu(id)
	}
}

func (m *menuExport) Event(id int32, eventID string, data dbus.Variant, timestamp uint32) *dbus.Error {
	m.handleEvent(id, eventID)
	return nil
}

func (m *menuExport) EventGroup(events []struct {
	ID      int32
	EventID string
	Data    dbus.Variant
	Time    uint32
}) ([]int32, *dbus.Error) {
	// libdbusmenu (used by Cinnamon's StatusNotifier watcher and most
	// GTK hosts) batches menu clicks through EventGroup rather than Event.
	errs := make([]int32, len(events))
	for _, ev := range events {
		m.handleEvent(ev.ID, ev.EventID)
	}
	return errs, nil
}

func (m *menuExport) AboutToShow(id int32) (bool, *dbus.Error) {
	// Our menu is static, but returning true makes hosts request a fresh
	// layout instead of opening an empty cached popup on first right-click.
	return true, nil
}

func (m *menuExport) AboutToShowGroup(ids []int32) ([]int32, []int32, *dbus.Error) {
	// Ask the host to refresh every queried item for the same reason.
	updates := make([]int32, len(ids))
	copy(updates, ids)
	return updates, nil, nil
}

type linuxTray struct {
	conn    *dbus.Conn
	busName string
	opts    *Options
	window  *x11Window
}

func argbPixels(pngData []byte, size int) []byte {
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil || img == nil {
		return nil
	}
	b := img.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return nil
	}
	out := make([]byte, 0, size*size*4)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			sx := b.Min.X + x*b.Dx()/size
			sy := b.Min.Y + y*b.Dy()/size
			c := color.NRGBAModel.Convert(img.At(sx, sy)).(color.NRGBA)
			out = append(out, c.A, c.R, c.G, c.B)
		}
	}
	return out
}

func startTray(opts *Options, w *x11Window) (*linuxTray, error) {
	conn, err := newSessionConn()
	if err != nil {
		return nil, err
	}
	busName := fmt.Sprintf("org.kde.StatusNotifierItem-%d-1", os.Getpid())
	reply, err := conn.RequestName(busName, dbus.NameFlagDoNotQueue)
	if err != nil || reply != dbus.RequestNameReplyPrimaryOwner {
		if err == nil {
			err = fmt.Errorf("tray name %s already taken", busName)
		}
		_ = conn.Close()
		return nil, err
	}
	tray := &linuxTray{conn: conn, busName: busName, opts: opts, window: w}

	var icons []sniIcon
	if pix := argbPixels(iconPNG, 64); pix != nil {
		icons = []sniIcon{{Width: 64, Height: 64, Pixels: pix}}
	}
	tooltipTitle := opts.DashboardURL
	if tooltipTitle == "" {
		tooltipTitle = "ChunkDrop Engine"
	}
	tooltip := sniToolTip{Title: tooltipTitle, Description: "ChunkDrop Engine"}

	sniProps := prop.Map{
		sniIface: {
			"Category":            {Value: "ApplicationStatus"},
			"Id":                  {Value: "chunkdrop-engine"},
			"Title":               {Value: "ChunkDrop Engine"},
			"Status":              {Value: "Active"},
			"WindowId":            {Value: int32(0)},
			"IconThemePath":       {Value: ""},
			"IconName":            {Value: ""},
			"IconPixmap":          {Value: icons},
			"OverlayIconName":     {Value: ""},
			"OverlayIconPixmap":   {Value: []sniIcon{}},
			"AttentionIconName":   {Value: ""},
			"AttentionIconPixmap": {Value: []sniIcon{}},
			"AttentionMovieName":  {Value: ""},
			"ToolTip":             {Value: tooltip},
			"ItemIsMenu":          {Value: false},
			"Menu":                {Value: menuPath},
		},
	}
	if _, err := prop.Export(conn, sniPath, sniProps); err != nil {
		tray.close()
		return nil, err
	}
	if err := conn.Export(&sniItem{tray: tray}, sniPath, sniIface); err != nil {
		tray.close()
		return nil, err
	}
	if err := conn.Export(introspectableXML(sniIntrospectXML), sniPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		tray.close()
		return nil, err
	}

	menuProps := prop.Map{
		menuIface: {
			"Version":       {Value: uint32(3)},
			"TextDirection": {Value: "ltr"},
			"Status":        {Value: "normal"},
			"IconThemePath": {Value: []string{}},
		},
	}
	if _, err := prop.Export(conn, menuPath, menuProps); err != nil {
		tray.close()
		return nil, err
	}
	if err := conn.Export(&menuExport{tray: tray}, menuPath, menuIface); err != nil {
		tray.close()
		return nil, err
	}
	if err := conn.Export(introspectableXML(menuIntrospectXML), menuPath, "org.freedesktop.DBus.Introspectable"); err != nil {
		tray.close()
		return nil, err
	}
	// Announce the initial static layout to hosts that wait for it
	// before querying GetLayout.
	_ = conn.Emit(menuPath, menuIface+".LayoutUpdated", uint32(1), int32(0))

	// Register with the StatusNotifierWatcher (Cinnamon, KDE, sway,
	// etc.). No watcher / no host = no tray host: caller falls back to
	// showing the window directly.
	if err := conn.Object("org.kde.StatusNotifierWatcher", "/StatusNotifierWatcher").
		Call("org.kde.StatusNotifierWatcher.RegisterStatusNotifierItem", 0, busName).Err; err != nil {
		tray.close()
		return nil, fmt.Errorf("no StatusNotifierWatcher: %w", err)
	}
	return tray, nil
}

func (t *linuxTray) close() {
	if t == nil || t.conn == nil {
		return
	}
	conn := t.conn
	t.conn = nil
	_, _ = conn.ReleaseName(t.busName)
	_ = conn.Close()
}

func (t *linuxTray) onMenu(id int32) {
	switch id {
	case menuOpenWindow:
		t.window.Show()
	case menuOpenDashboard:
		t.window.post(func() { t.window.dispatch(actOpenDashboard) })
	case menuOpenSync:
		t.window.post(func() { t.window.dispatch(actOpenSync) })
	case menuOpenConfig:
		t.window.post(func() { t.window.dispatch(actOpenConfig) })
	case menuQuit:
		go t.opts.quit()
	}
}
