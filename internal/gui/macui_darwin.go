//go:build darwin

package gui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/png"
	"net"
	"os"
	"runtime"
	"structs"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

// NSPoint/NSSize/NSRect mirror the Cocoa geometry structs with explicit
// HostLayout padding markers so purego's ABI handling matches Apple's.
type NSPoint struct {
	_    structs.HostLayout
	X, Y float64
}

type NSSize struct {
	_             structs.HostLayout
	Width, Height float64
}

type NSRect struct {
	_      structs.HostLayout
	Origin NSPoint
	Size   NSSize
}

func nsRect(x, y, w, h float64) NSRect {
	return NSRect{Origin: NSPoint{X: x, Y: y}, Size: NSSize{Width: w, Height: h}}
}

// RunMacHelper is called at the very start of main(). When the process
// was started as the AppKit helper for a running engine, it runs the
// Cocoa event loop on the process's real main thread and returns true.
func RunMacHelper() (int, bool) {
	if os.Getenv("CHUNKDROP_MAC_HELPER") == "" {
		return 0, false
	}
	return runMacHelper(), true
}

var (
	sel_alloc           = objc.RegisterName("alloc")
	sel_init            = objc.RegisterName("init")
	sel_new             = objc.RegisterName("new")
	sel_release         = objc.RegisterName("release")
	sel_center          = objc.RegisterName("center")
	sel_bounds          = objc.RegisterName("bounds")
	sel_frame           = objc.RegisterName("frame")
	sel_visibleFrame    = objc.RegisterName("visibleFrame")
	sel_setFrame        = objc.RegisterName("setFrame:")
	sel_setNeedsDisp    = objc.RegisterName("setNeedsDisplay:")
	sel_setTitle        = objc.RegisterName("setTitle:")
	sel_setMenu         = objc.RegisterName("setMenu:")
	sel_setImage        = objc.RegisterName("setImage:")
	sel_setSize         = objc.RegisterName("setSize:")
	sel_setTarget       = objc.RegisterName("setTarget:")
	sel_setToolTip      = objc.RegisterName("setToolTip:")
	sel_setDelegate     = objc.RegisterName("setDelegate:")
	sel_setContentView  = objc.RegisterName("setContentView:")
	sel_setContentSize  = objc.RegisterName("setContentSize:")
	sel_setContentMin   = objc.RegisterName("setContentMinSize:")
	sel_setReleased     = objc.RegisterName("setReleasedWhenClosed:")
	sel_makeKeyAndFront = objc.RegisterName("makeKeyAndOrderFront:")
	sel_orderOut        = objc.RegisterName("orderOut:")
	sel_activate        = objc.RegisterName("activateIgnoringOtherApps:")
	sel_addItem         = objc.RegisterName("addItem:")
	sel_button          = objc.RegisterName("button")
	sel_setTemplate     = objc.RegisterName("setTemplate:")

	sel_sharedApplication = objc.RegisterName("sharedApplication")
	sel_setActivation     = objc.RegisterName("setActivationPolicy:")
	sel_run               = objc.RegisterName("run")

	sel_initWithContentRect = objc.RegisterName("initWithContentRect:styleMask:backing:defer:")
	sel_initWithFrame       = objc.RegisterName("initWithFrame:")
	sel_initWithData        = objc.RegisterName("initWithData:")
	sel_initWithTitle       = objc.RegisterName("initWithTitle:action:keyEquivalent:")
	sel_stringWithUTF8      = objc.RegisterName("stringWithUTF8String:")
	sel_dataWithBytes       = objc.RegisterName("dataWithBytes:length:")
	sel_drawInRect          = objc.RegisterName("drawInRect:fromRect:operation:fraction:")
	sel_separatorItem       = objc.RegisterName("separatorItem")
	sel_systemStatusBar     = objc.RegisterName("systemStatusBar")
	sel_statusItemWithLen   = objc.RegisterName("statusItemWithLength:")

	sel_locationInWindow = objc.RegisterName("locationInWindow")
	sel_convertPoint     = objc.RegisterName("convertPoint:fromView:")

	sel_scheduledTimer = objc.RegisterName("scheduledTimerWithTimeInterval:target:selector:userInfo:repeats:")

	sel_generalPasteboard = objc.RegisterName("generalPasteboard")
	sel_clearContents     = objc.RegisterName("clearContents")
	sel_setStringForType  = objc.RegisterName("setString:forType:")

	sel_drawRect     = objc.RegisterName("drawRect:")
	sel_mouseDown    = objc.RegisterName("mouseDown:")
	sel_isOpaque     = objc.RegisterName("isOpaque")
	sel_shouldClose  = objc.RegisterName("windowShouldClose:")
	sel_didEndResize = objc.RegisterName("windowDidEndLiveResize:")
	sel_tick         = objc.RegisterName("tick:")

	sel_openWindow    = objc.RegisterName("openWindow:")
	sel_openDashboard = objc.RegisterName("openDashboard:")
	sel_openSync      = objc.RegisterName("openSync:")
	sel_openConfig    = objc.RegisterName("openConfig:")
	sel_quitApp       = objc.RegisterName("quitApp:")
)

var (
	macClassesOnce sync.Once
	macClassesErr  error
	macViewClass   objc.Class
	macDelegateCls objc.Class
	macMenuTgtCls  objc.Class
	macTimerCls    objc.Class
)

func initMacClasses() error {
	macClassesOnce.Do(func() {
		macViewClass, macClassesErr = objc.RegisterClass(
			"ChunkDropView",
			objc.GetClass("NSView"),
			nil,
			nil,
			[]objc.MethodDef{
				{Cmd: sel_drawRect, Fn: macViewDrawRect},
				{Cmd: sel_mouseDown, Fn: macViewMouseDown},
				{Cmd: sel_isOpaque, Fn: macViewIsOpaque},
			},
		)
		if macClassesErr != nil {
			return
		}
		macDelegateCls, macClassesErr = objc.RegisterClass(
			"ChunkDropWindowDelegate",
			objc.GetClass("NSObject"),
			nil,
			nil,
			[]objc.MethodDef{
				{Cmd: sel_shouldClose, Fn: macWindowShouldClose},
				{Cmd: sel_didEndResize, Fn: macWindowDidEndLiveResize},
			},
		)
		if macClassesErr != nil {
			return
		}
		macMenuTgtCls, macClassesErr = objc.RegisterClass(
			"ChunkDropMenuTarget",
			objc.GetClass("NSObject"),
			nil,
			nil,
			[]objc.MethodDef{
				{Cmd: sel_openWindow, Fn: macMenuOpenWindow},
				{Cmd: sel_openDashboard, Fn: macMenuOpenDashboard},
				{Cmd: sel_openSync, Fn: macMenuOpenSync},
				{Cmd: sel_openConfig, Fn: macMenuOpenConfig},
				{Cmd: sel_quitApp, Fn: macMenuQuit},
			},
		)
		if macClassesErr != nil {
			return
		}
		macTimerCls, macClassesErr = objc.RegisterClass(
			"ChunkDropTimerTarget",
			objc.GetClass("NSObject"),
			nil,
			nil,
			[]objc.MethodDef{
				{Cmd: sel_tick, Fn: macTimerTick},
			},
		)
	})
	return macClassesErr
}

type macHelper struct {
	conn     net.Conn
	renderer *uiRenderer

	msgCh  chan macMsg
	outCh  chan macClientMsg
	goneCh chan struct{}
	goneOn sync.Once

	nsApp        objc.ID
	wnd          objc.ID
	view         objc.ID
	imageID      objc.ID
	delegate     objc.ID
	statusItem   objc.ID
	statusButton objc.ID
	statusMenu   objc.ID
	trayActive   bool
	visible      bool

	state    macState
	hasState bool
	hadState bool
	lastOpen bool
	width    int
	height   int
	minH     int
	zones    []zone
}

var activeHelper *macHelper

func nsString(s string) objc.ID {
	return objc.ID(objc.GetClass("NSString")).Send(sel_stringWithUTF8, s)
}

func nsImageFromBytes(data []byte) objc.ID {
	if len(data) == 0 {
		return 0
	}
	nsData := objc.ID(objc.GetClass("NSData")).Send(sel_dataWithBytes,
		unsafe.Pointer(&data[0]), uintptr(len(data)))
	runtime.KeepAlive(data)
	if nsData == 0 {
		return 0
	}
	img := objc.ID(objc.GetClass("NSImage")).Send(sel_alloc).Send(sel_initWithData, nsData)
	return img
}

func runMacHelper() int {
	runtime.LockOSThread()
	sock := os.Getenv("CHUNKDROP_MAC_SOCKET")
	conn, err := net.Dial("unix", sock)
	if err != nil {
		return 1
	}
	if _, err := purego.Dlopen("/System/Library/Frameworks/Cocoa.framework/Cocoa",
		purego.RTLD_GLOBAL|purego.RTLD_LAZY); err != nil {
		_ = conn.Close()
		return 1
	}
	renderer, err := newUIRenderer()
	if err != nil {
		_ = conn.Close()
		return 1
	}
	if err := initMacClasses(); err != nil {
		_ = conn.Close()
		return 1
	}
	h := &macHelper{
		conn:     conn,
		renderer: renderer,
		msgCh:    make(chan macMsg, 32),
		outCh:    make(chan macClientMsg, 32),
		goneCh:   make(chan struct{}),
	}
	activeHelper = h
	if err := h.setup(); err != nil {
		_ = conn.Close()
		return 1
	}
	go h.readLoop()
	go h.writeLoop()
	h.sendOut(macClientMsg{Type: "ready"})
	h.nsApp.Send(sel_run)
	return 0
}

func (h *macHelper) markGone() {
	h.goneOn.Do(func() { close(h.goneCh) })
}

func (h *macHelper) sendOut(m macClientMsg) {
	select {
	case h.outCh <- m:
	case <-h.goneCh:
	}
}

func (h *macHelper) sendAction(a string) {
	h.sendOut(macClientMsg{Type: "action", Action: a})
}

func (h *macHelper) readLoop() {
	dec := json.NewDecoder(h.conn)
	for {
		var m macMsg
		if err := dec.Decode(&m); err != nil {
			h.markGone()
			return
		}
		select {
		case h.msgCh <- m:
		case <-h.goneCh:
			return
		}
	}
}

func (h *macHelper) writeLoop() {
	enc := json.NewEncoder(h.conn)
	for {
		select {
		case m := <-h.outCh:
			if err := enc.Encode(m); err != nil {
				h.markGone()
				return
			}
		case <-h.goneCh:
			return
		}
	}
}

func (h *macHelper) setup() error {
	nsApp := objc.ID(objc.GetClass("NSApplication")).Send(sel_sharedApplication)
	nsApp.Send(sel_setActivation, uint64(1)) // NSApplicationActivationPolicyAccessory
	h.nsApp = nsApp

	screen := objc.ID(objc.GetClass("NSScreen")).Send(objc.RegisterName("mainScreen"))
	screenW := 0
	if screen != 0 {
		fr := objc.Send[NSRect](screen, sel_frame)
		screenW = int(fr.Size.Width)
	}
	h.width = initialWindowWidth(screenW)
	h.height = 360
	if h.height < winMinW/4 {
		h.height = 300
	}

	rect := nsRect(0, 0, float64(h.width), float64(h.height))
	wnd := objc.ID(objc.GetClass("NSWindow")).Send(sel_alloc)
	style := uint64(1 | 2 | 4 | 8) // titled | closable | miniaturizable | resizable
	wnd = wnd.Send(sel_initWithContentRect, rect, style, uint64(2), false)
	if wnd == 0 {
		return fmt.Errorf("NSWindow init failed")
	}
	h.wnd = wnd
	wnd.Send(sel_setReleased, false)
	wnd.Send(sel_setTitle, nsString("ChunkDrop Engine"))

	view := objc.ID(macViewClass).Send(sel_alloc).Send(sel_initWithFrame, rect)
	delegate := objc.ID(macDelegateCls).Send(sel_new)
	if view == 0 || delegate == 0 {
		return fmt.Errorf("view init failed")
	}
	h.view = view
	h.delegate = delegate
	wnd.Send(sel_setContentView, view)
	wnd.Send(sel_setDelegate, delegate)
	wnd.Send(sel_setContentMin, NSSize{Width: winMinW, Height: 300})
	wnd.Send(sel_center)

	h.setupStatusItem()

	timerTarget := objc.ID(macTimerCls).Send(sel_new)
	if timerTarget != 0 {
		cls := objc.ID(objc.GetClass("NSTimer"))
		cls.Send(sel_scheduledTimer, 0.04, timerTarget, sel_tick, objc.ID(0), true)
	}
	return nil
}

func (h *macHelper) setupStatusItem() {
	bar := objc.ID(objc.GetClass("NSStatusBar")).Send(sel_systemStatusBar)
	if bar == 0 {
		return
	}
	item := bar.Send(sel_statusItemWithLen, -1.0)
	if item == 0 {
		return
	}
	button := item.Send(sel_button)
	h.statusButton = button
	if button != 0 {
		if img := nsImageFromBytes(iconPNG); img != 0 {
			img.Send(sel_setSize, NSSize{Width: 18, Height: 18})
			img.Send(sel_setTemplate, false)
			button.Send(sel_setImage, img)
			img.Send(sel_release)
		}
	}
	menu := objc.ID(objc.GetClass("NSMenu")).Send(sel_alloc).Send(sel_init)
	target := objc.ID(macMenuTgtCls).Send(sel_new)
	if menu == 0 || target == 0 {
		return
	}
	add := func(title, action, key string) {
		mi := objc.ID(objc.GetClass("NSMenuItem")).Send(sel_alloc)
		mi = mi.Send(sel_initWithTitle, nsString(title), objc.RegisterName(action), nsString(key))
		if mi != 0 {
			mi.Send(sel_setTarget, target)
			menu.Send(sel_addItem, mi)
			mi.Send(sel_release)
		}
	}
	add("Open window", "openWindow:", "")
	add("Open dashboard", "openDashboard:", "")
	add("Open sync folder", "openSync:", "")
	add("Open config folder", "openConfig:", "")
	sep := objc.ID(objc.GetClass("NSMenuItem")).Send(sel_separatorItem)
	if sep != 0 {
		menu.Send(sel_addItem, sep)
	}
	add("Quit", "quitApp:", "q")
	item.Send(sel_setMenu, menu)
	h.statusItem = item
	h.statusMenu = menu
	h.trayActive = true
}

func (h *macHelper) uiState() uiRenderState {
	st := h.state
	opts := &Options{
		DashboardURL: st.DashboardURL,
		SyncDir:      st.SyncDir,
		ConfigPath:   st.ConfigPath,
		LogFile:      st.LogFile,
	}
	return uiRenderState{
		opts:       opts,
		logsOpen:   st.LogsOpen,
		logs:       st.Logs,
		debugOn:    st.DebugOn,
		statusMsg:  st.StatusMsg,
		linkState:  st.LinkState,
		linkDetail: st.LinkDetail,
		now:        time.Now(),
	}
}

func (h *macHelper) syncViewSizeFrom(view objc.ID) bool {
	if view == 0 {
		return false
	}
	b := objc.Send[NSRect](view, sel_bounds)
	w := int(b.Size.Width + 0.5)
	hh := int(b.Size.Height + 0.5)
	if w < winMinW {
		w = winMinW
	}
	if hh < 1 {
		hh = 1
	}
	if w != h.width || hh != h.height {
		h.width, h.height = w, hh
		return true
	}
	return false
}

func (h *macHelper) syncViewSize() bool {
	return h.syncViewSizeFrom(h.view)
}

func (h *macHelper) maxWindowHeight() int {
	screen := objc.ID(objc.GetClass("NSScreen")).Send(objc.RegisterName("mainScreen"))
	if screen == 0 {
		return 0
	}
	fr := objc.Send[NSRect](screen, sel_visibleFrame)
	maxH := int(fr.Size.Height) - 80
	if maxH < winLogsMin {
		maxH = winLogsMin
	}
	return maxH
}

func (h *macHelper) setContentSize(w, hh int) {
	if h.wnd == 0 {
		return
	}
	h.wnd.Send(sel_setContentSize, NSSize{Width: float64(w), Height: float64(hh)})
}

func (h *macHelper) renderFrame() bool {
	if h.renderer == nil || !h.hasState {
		return false
	}
	img, zones, minH := h.renderer.draw(h.uiState(), h.width, h.height)
	h.zones = zones
	if minH != h.minH {
		h.minH = minH
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return false
	}
	imgID := nsImageFromBytes(buf.Bytes())
	if imgID == 0 {
		return false
	}
	if h.imageID != 0 {
		h.imageID.Send(sel_release)
	}
	h.imageID = imgID
	return true
}

func (h *macHelper) applyState(st macState) {
	if h.syncViewSize() {
		// Width changed since the last frame; the next render picks it up.
	}
	h.state = st
	h.hasState = true
	plan := h.renderer.layout(h.uiState(), h.width, 0)
	h.minH = plan.minH
	if h.wnd != 0 {
		h.wnd.Send(sel_setContentMin, NSSize{Width: winMinW, Height: float64(plan.minH)})
	}

	targetH := h.height
	switch {
	case !h.hadState:
		targetH = plan.minH
		if st.LogsOpen {
			targetH = plan.height
		}
	case st.LogsOpen != h.lastOpen:
		if st.LogsOpen {
			targetH = plan.height
			if maxH := h.maxWindowHeight(); maxH > 0 && targetH > maxH {
				if maxH < plan.minH {
					maxH = plan.minH
				}
				targetH = maxH
			}
		} else {
			targetH = plan.minH
		}
	case st.LogsOpen && h.height < plan.minH:
		targetH = plan.minH
	}
	if targetH != h.height {
		h.width = plan.width
		h.height = targetH
		h.setContentSize(h.width, h.height)
	}
	h.hadState = true
	h.lastOpen = st.LogsOpen
	if h.statusButton != 0 && st.DashboardURL != "" {
		h.statusButton.Send(sel_setToolTip, nsString(st.DashboardURL))
	}
	if h.renderFrame() && h.view != 0 {
		h.view.Send(sel_setNeedsDisp, true)
	}
	if !h.trayActive && !h.visible {
		h.showWindow()
	}
}

func (h *macHelper) showWindow() {
	if h.wnd == 0 {
		return
	}
	h.nsApp.Send(sel_activate, true)
	h.wnd.Send(sel_makeKeyAndFront, objc.ID(0))
	h.visible = true
}

func (h *macHelper) hideWindow() {
	if h.wnd == 0 {
		return
	}
	h.wnd.Send(sel_orderOut, objc.ID(0))
	h.visible = false
}

func (h *macHelper) autoFitHeight() {
	if h == nil || !h.hasState || h.wnd == 0 {
		return
	}
	h.syncViewSize()
	plan := h.renderer.layout(h.uiState(), h.width, 0)
	h.minH = plan.minH
	h.wnd.Send(sel_setContentMin, NSSize{Width: winMinW, Height: float64(plan.minH)})
	target := plan.minH
	if h.state.LogsOpen {
		if h.height >= target {
			return
		}
	} else if h.height == target {
		return
	}
	h.height = target
	h.setContentSize(h.width, target)
	h.renderFrame()
	if h.view != 0 {
		h.view.Send(sel_setNeedsDisp, true)
	}
}

func (h *macHelper) handleClick(x, y int) {
	if !h.hasState {
		return
	}
	for _, z := range h.zones {
		if x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h {
			h.dispatch(z.act)
			return
		}
	}
}

func (h *macHelper) dispatch(act action) {
	switch act {
	case actCopyDashboard:
		pb := objc.ID(objc.GetClass("NSPasteboard")).Send(sel_generalPasteboard)
		ok := false
		if pb != 0 {
			pb.Send(sel_clearContents)
			ok = objc.Send[bool](pb, sel_setStringForType,
				nsString(h.state.DashboardURL), nsString("public.utf8-plain-text"))
		}
		if ok {
			h.sendAction(string(actCopyDashboard))
		} else {
			h.sendAction("copy-failed")
		}
	default:
		h.sendAction(string(act))
	}
}

func macTimerTick(id objc.ID, cmd objc.SEL, timer objc.ID) {
	h := activeHelper
	if h == nil {
		return
	}
	select {
	case <-h.goneCh:
		os.Exit(0)
	default:
	}
	for {
		select {
		case msg := <-h.msgCh:
			switch msg.Type {
			case "state":
				if msg.State != nil {
					h.applyState(*msg.State)
				}
			case "show":
				h.showWindow()
			case "quit":
				os.Exit(0)
			}
		case <-h.goneCh:
			os.Exit(0)
		default:
			return
		}
	}
}

func macViewDrawRect(id objc.ID, cmd objc.SEL, rect NSRect) {
	h := activeHelper
	if h == nil {
		return
	}
	if h.syncViewSizeFrom(id) || (h.imageID == 0 && h.hasState) {
		h.renderFrame()
	}
	if h.imageID != 0 {
		bounds := objc.Send[NSRect](id, sel_bounds)
		h.imageID.Send(sel_drawInRect, bounds, NSRect{}, uint64(2), 1.0)
	}
}

func macViewMouseDown(id objc.ID, cmd objc.SEL, event objc.ID) {
	h := activeHelper
	if h == nil || event == 0 {
		return
	}
	pt := objc.Send[NSPoint](event, sel_locationInWindow)
	local := objc.Send[NSPoint](id, sel_convertPoint, pt, objc.ID(0))
	bounds := objc.Send[NSRect](id, sel_bounds)
	x := int(local.X + 0.5)
	y := int(bounds.Size.Height - local.Y + 0.5)
	h.handleClick(x, y)
}

func macViewIsOpaque(id objc.ID, cmd objc.SEL) bool { return true }

func macWindowShouldClose(id objc.ID, cmd objc.SEL, window objc.ID) bool {
	h := activeHelper
	if h == nil {
		return true
	}
	if h.trayActive {
		h.hideWindow()
		return false
	}
	h.sendAction("quit")
	h.hideWindow()
	return false
}

func macWindowDidEndLiveResize(id objc.ID, cmd objc.SEL, notification objc.ID) {
	if h := activeHelper; h != nil {
		h.autoFitHeight()
	}
}

func macMenuOpenWindow(id objc.ID, cmd objc.SEL, sender objc.ID) {
	if h := activeHelper; h != nil {
		h.showWindow()
	}
}

func macMenuOpenDashboard(id objc.ID, cmd objc.SEL, sender objc.ID) {
	if h := activeHelper; h != nil {
		h.sendAction(string(actOpenDashboard))
	}
}

func macMenuOpenSync(id objc.ID, cmd objc.SEL, sender objc.ID) {
	if h := activeHelper; h != nil {
		h.sendAction(string(actOpenSync))
	}
}

func macMenuOpenConfig(id objc.ID, cmd objc.SEL, sender objc.ID) {
	if h := activeHelper; h != nil {
		h.sendAction(string(actOpenConfig))
	}
}

func macMenuQuit(id objc.ID, cmd objc.SEL, sender objc.ID) {
	if h := activeHelper; h != nil {
		h.sendAction("quit")
	}
}
