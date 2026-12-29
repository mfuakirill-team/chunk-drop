//go:build linux

package gui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

type x11Atoms struct {
	wmProtocols     xproto.Atom
	wmDeleteWindow  xproto.Atom
	wmNormalHints   xproto.Atom
	wmSizeHints     xproto.Atom
	netWmName       xproto.Atom
	netWmIcon       xproto.Atom
	netActiveWindow xproto.Atom
	utf8String      xproto.Atom
	stringAtom      xproto.Atom
	textAtom        xproto.Atom
	clipboard       xproto.Atom
	targets         xproto.Atom
}

type xEvent struct {
	ev  xgb.Event
	err error
}

type x11Window struct {
	conn     *xgb.Conn
	screen   xproto.ScreenInfo
	wid      xproto.Window
	gc       xproto.Gcontext
	atoms    x11Atoms
	opts     *Options
	renderer *uiRenderer

	evCh  chan xEvent
	cmdCh chan func()
	done  chan struct{}

	closeOnce   sync.Once
	doneOnce    sync.Once
	trayActive  bool
	visible     bool
	logsOpen    bool
	zones       []zone
	statusMsg   string
	statusUntil time.Time
	calendar    string
	clipboard   string
	width       int
	height      int
	minH        int
	resizeGen   int
	lastKey     string
	back        xproto.Pixmap
	backW       int
	backH       int
	bgCleared   bool
}

func internAtom(c *xgb.Conn, name string) (xproto.Atom, error) {
	reply, err := xproto.InternAtom(c, false, uint16(len(name)), name).Reply()
	if err != nil {
		return 0, err
	}
	return reply.Atom, nil
}

func (w *x11Window) setTitle(title string) {
	_ = xproto.ChangePropertyChecked(w.conn, xproto.PropModeReplace, w.wid,
		w.atoms.netWmName, w.atoms.utf8String, 8,
		uint32(len(title)), []byte(title)).Check()
	_ = xproto.ChangePropertyChecked(w.conn, xproto.PropModeReplace, w.wid,
		xproto.AtomWmName, xproto.AtomString, 8,
		uint32(len(title)), []byte(title)).Check()
}

func (w *x11Window) setIcon() {
	img, err := png.Decode(strings.NewReader(string(iconPNG)))
	if err != nil || img == nil {
		return
	}
	const sz = 48
	b := img.Bounds()
	data := make([]byte, 0, (2+sz*sz)*4)
	appendU32 := func(v uint32) {
		var t [4]byte
		xgb.Put32(t[:], v)
		data = append(data, t[:]...)
	}
	appendU32(sz)
	appendU32(sz)
	for y := 0; y < sz; y++ {
		for x := 0; x < sz; x++ {
			sx := b.Min.X + x*b.Dx()/sz
			sy := b.Min.Y + y*b.Dy()/sz
			r, g, bl, a := img.At(sx, sy).RGBA()
			// _NET_WM_ICON wants ARGB in the client's byte order
			// (packed as a CARD32 by ChangeProperty format=32).
			appendU32((a&0xff00)<<16 | (r&0xff00)<<8 | (g & 0xff00) | (bl >> 8))
		}
	}
	_ = xproto.ChangePropertyChecked(w.conn, xproto.PropModeReplace, w.wid,
		w.atoms.netWmIcon, xproto.AtomCardinal, 32, uint32(len(data)/4), data).Check()
}

func sizeHintValues(minW, minH int) []uint32 {
	// WM_NORMAL_HINTS / WM_SIZE_HINTS: 18 CARD32 values:
	// x, y, width, height, min_width, min_height, max_width, max_height, ...
	// Width is resizable (bounded below by the responsive layout minimum);
	// height follows content and the log panel, so only PMinSize is set.
	vals := make([]uint32, 18)
	vals[0] = 16 // PMinSize
	vals[4] = uint32(minW)
	vals[5] = uint32(minH)
	return vals
}

func (w *x11Window) setSizeHints(minW, minH int) {
	vals := sizeHintValues(minW, minH)
	data := make([]byte, len(vals)*4)
	for i, v := range vals {
		xgb.Put32(data[i*4:], v)
	}
	_ = xproto.ChangePropertyChecked(w.conn, xproto.PropModeReplace, w.wid,
		w.atoms.wmNormalHints, w.atoms.wmSizeHints, 32,
		uint32(len(vals)), data).Check()
}

func newX11Window(opts *Options) (*x11Window, error) {
	conn, err := xgb.NewConn()
	if err != nil {
		return nil, fmt.Errorf("X11 connect: %w", err)
	}
	screen := xproto.Setup(conn).DefaultScreen(conn)
	if screen == nil {
		conn.Close()
		return nil, fmt.Errorf("X11: no default screen")
	}
	renderer, err := newUIRenderer()
	if err != nil {
		conn.Close()
		return nil, fmt.Errorf("fonts: %w", err)
	}
	initialW := initialWindowWidth(int(screen.WidthInPixels))
	initialImg, _, initialMinH := renderer.draw(uiRenderState{
		opts:    opts,
		debugOn: opts.debugEnabled(),
		now:     time.Now(),
	}, initialW, 0)
	initialH := initialImg.Bounds().Dy()
	w := &x11Window{
		conn:     conn,
		screen:   *screen,
		opts:     opts,
		renderer: renderer,
		evCh:     make(chan xEvent, 64),
		cmdCh:    make(chan func(), 16),
		done:     make(chan struct{}),
		width:    initialW,
		height:   initialH,
		minH:     initialMinH,
	}
	intern := func(name string) (xproto.Atom, error) { return internAtom(conn, name) }
	if w.atoms.wmProtocols, err = intern("WM_PROTOCOLS"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.wmDeleteWindow, err = intern("WM_DELETE_WINDOW"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.wmNormalHints, err = intern("WM_NORMAL_HINTS"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.wmSizeHints, err = intern("WM_SIZE_HINTS"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.netWmName, err = intern("_NET_WM_NAME"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.netWmIcon, err = intern("_NET_WM_ICON"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.netActiveWindow, err = intern("_NET_ACTIVE_WINDOW"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.utf8String, err = intern("UTF8_STRING"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.stringAtom, err = intern("STRING"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.textAtom, err = intern("TEXT"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.clipboard, err = intern("CLIPBOARD"); err != nil {
		conn.Close()
		return nil, err
	}
	if w.atoms.targets, err = intern("TARGETS"); err != nil {
		conn.Close()
		return nil, err
	}

	wid, err := xproto.NewWindowId(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	gc, err := xproto.NewGcontextId(conn)
	if err != nil {
		conn.Close()
		return nil, err
	}
	w.wid, w.gc = wid, gc

	winX := (int(w.screen.WidthInPixels) - initialW) / 2
	winY := (int(w.screen.HeightInPixels) - initialH) / 2
	if winX < 0 {
		winX = 0
	}
	if winY < 0 {
		winY = 0
	}
	// Give the window our background color so newly exposed areas during
	// interactive resizing are painted instead of showing garbage until
	// the next blit arrives.
	var bgPixel uint32 = 0xf4f6fb
	if w.screen.RootDepth < 24 {
		bgPixel = 0
	}
	if err := xproto.CreateWindowChecked(conn, w.screen.RootDepth, wid, w.screen.Root,
		int16(winX), int16(winY), uint16(initialW), uint16(initialH), 0,
		xproto.WindowClassInputOutput, w.screen.RootVisual, xproto.CwBackPixel,
		[]uint32{bgPixel}).Check(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("X11 create window: %w", err)
	}
	if err := xproto.CreateGCChecked(conn, gc, xproto.Drawable(wid), 0, []uint32{}).Check(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("X11 create gc: %w", err)
	}
	mask := uint32(xproto.EventMaskExposure | xproto.EventMaskButtonPress |
		xproto.EventMaskStructureNotify | xproto.EventMaskPropertyChange)
	if err := xproto.ChangeWindowAttributesChecked(conn, wid,
		xproto.CwEventMask, []uint32{mask}).Check(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("X11 event mask: %w", err)
	}
	w.setTitle("ChunkDrop Engine")
	w.setIcon()
	w.setSizeHints(winMinW, initialMinH)
	proto := make([]byte, 4)
	xgb.Put32(proto, uint32(w.atoms.wmDeleteWindow))
	_ = xproto.ChangePropertyChecked(conn, xproto.PropModeReplace, wid,
		w.atoms.wmProtocols, xproto.AtomAtom, 32, 1, proto).Check()
	conn.Sync()
	return w, nil
}

// start launches the event loop goroutine. show controls whether the
// window is mapped at startup.
func (w *x11Window) start(show bool) {
	go w.readLoop()
	go w.runLoop(show)
}

func (w *x11Window) readLoop() {
	for {
		ev, err := w.conn.WaitForEvent()
		if ev == nil && err == nil {
			return
		}
		select {
		case w.evCh <- xEvent{ev: ev, err: err}:
		case <-w.done:
			return
		}
	}
}

func (w *x11Window) post(fn func()) {
	select {
	case w.cmdCh <- fn:
	case <-w.done:
	}
}

func (w *x11Window) stopDone() {
	w.doneOnce.Do(func() { close(w.done) })
}

// Show maps, raises and activates the control window.
func (w *x11Window) Show() {
	w.post(func() { w.showLocked() })
}

func (w *x11Window) showLocked() {
	if !w.visible {
		xproto.MapWindow(w.conn, w.wid)
		w.visible = true
		w.lastKey = ""
		w.refresh(true)
	} else {
		xproto.ConfigureWindow(w.conn, w.wid, xproto.ConfigWindowStackMode,
			[]uint32{uint32(xproto.StackModeAbove)})
		w.refresh(true)
	}
	// After the first frame is on screen, stop asking the X server to
	// clear newly exposed regions to the background color on every
	// resize step (that clear is what shows up as a white flash).
	w.clearBackground()
	ev := activeWindowMessage(w.wid, w.atoms.netActiveWindow)
	_ = xproto.SendEvent(w.conn, false, w.screen.Root,
		uint32(xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify), string(ev.Bytes())).Check()
}

func (w *x11Window) clearBackground() {
	if w.bgCleared {
		return
	}
	w.bgCleared = true
	// Background pixmap None: no server-side fill on resize/expose.
	_ = xproto.ChangeWindowAttributesChecked(w.conn, w.wid,
		xproto.CwBackPixmap, []uint32{0}).Check()
}

// activeWindowMessage builds an EWMH _NET_ACTIVE_WINDOW ClientMessage.
// xgb's ClientMessageEvent.Bytes serializes the union through Data8, so
// Data8 must be populated (using only Data32 panics inside xgb).
func activeWindowMessage(wid xproto.Window, atom xproto.Atom) xproto.ClientMessageEvent {
	data := make([]byte, 20)
	xgb.Put32(data[0:], 2) // source indication: pager/taskbar
	return xproto.ClientMessageEvent{
		Format: 32,
		Window: wid,
		Type:   atom,
		Data:   xproto.ClientMessageDataUnion{Data8: data},
	}
}

func (w *x11Window) hideLocked() {
	if w.visible {
		xproto.UnmapWindow(w.conn, w.wid)
		w.visible = false
	}
}

func (w *x11Window) runLoop(show bool) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	if show {
		w.showLocked()
	} else {
		w.visible = false
	}
	for {
		select {
		case <-w.done:
			return
		case fn := <-w.cmdCh:
			fn()
		case e := <-w.evCh:
			if e.ev != nil {
				w.handleEvent(e.ev)
			}
		case <-ticker.C:
			if w.visible {
				if !w.statusUntil.IsZero() && time.Now().After(w.statusUntil) {
					w.statusMsg = ""
					w.statusUntil = time.Time{}
					w.lastKey = ""
				}
				w.refresh(false)
			}
		}
	}
}

func (w *x11Window) handleEvent(ev xgb.Event) {
	switch e := ev.(type) {
	case xproto.ExposeEvent:
		if e.Window == w.wid && e.Count == 0 {
			w.refresh(true)
		}
	case xproto.ButtonPressEvent:
		if e.Event == w.wid && e.Detail == 1 {
			x, y := int(e.EventX), int(e.EventY)
			for _, z := range w.zones {
				if x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h {
					w.dispatch(z.act)
					return
				}
			}
		}
	case xproto.ConfigureNotifyEvent:
		if e.Window == w.wid {
			nw, nh := int(e.Width), int(e.Height)
			if nw != w.width || nh != w.height {
				w.width, w.height = nw, nh
				w.lastKey = ""
				w.refresh(true)
				// Wait for interactive resizing to settle, then fit the
				// collapsed height back to the content (or ensure the
				// expanded log panel has its minimum height).
				w.resizeGen++
				gen := w.resizeGen
				time.AfterFunc(250*time.Millisecond, func() {
					w.post(func() {
						if w.resizeGen == gen {
							w.autoFitHeight()
						}
					})
				})
			}
		}
	case xproto.ClientMessageEvent:
		if e.Format == 32 && e.Type == w.atoms.wmProtocols &&
			len(e.Data.Data32) > 0 && xproto.Atom(e.Data.Data32[0]) == w.atoms.wmDeleteWindow {
			if w.trayActive {
				w.hideLocked()
			} else {
				w.opts.quit()
			}
		}
	case xproto.SelectionRequestEvent:
		w.handleSelectionRequest(e)
	case xproto.DestroyNotifyEvent:
		if e.Window == w.wid {
			w.stopDone()
		}
	}
}

func (w *x11Window) toast(msg string) {
	w.statusMsg = msg
	w.statusUntil = time.Now().Add(4 * time.Second)
	w.lastKey = ""
	w.refresh(true)
}

func (w *x11Window) configureHeight(h int) {
	if h <= 0 || h > 65535 {
		return
	}
	xproto.ConfigureWindow(w.conn, w.wid, xproto.ConfigWindowHeight,
		[]uint32{uint32(h)})
}

// autoFitHeight runs after an interactive resize settles. Collapsed
// windows snap back to their content height; expanded log panels keep a
// user-chosen larger height but never stay below their minimum.
func (w *x11Window) autoFitHeight() {
	if !w.visible {
		return
	}
	plan := w.renderer.layout(uiRenderState{
		opts:      w.opts,
		logsOpen:  w.logsOpen,
		debugOn:   w.opts.debugEnabled(),
		statusMsg: w.statusMsg,
		now:       time.Now(),
	}, w.width, w.height)
	target := plan.minH
	if w.logsOpen {
		if w.height >= target {
			return
		}
	} else if w.height == target {
		return
	}
	w.configureHeight(target)
}

func (w *x11Window) dispatch(act action) {
	switch act {
	case actOpenDashboard:
		if err := w.opts.openURL(w.opts.DashboardURL); err != nil {
			w.toast("open failed: " + err.Error())
		} else {
			w.toast("opened dashboard in browser")
		}
	case actCopyDashboard:
		w.clipboard = w.opts.DashboardURL
		xproto.SetSelectionOwner(w.conn, w.wid, w.atoms.clipboard, 0)
		w.toast("copied dashboard address")
	case actOpenSync:
		if err := w.opts.openFolder(w.opts.SyncDir); err != nil {
			w.toast("open failed: " + err.Error())
		} else {
			w.toast("opened sync folder")
		}
	case actOpenConfig:
		if err := w.opts.openConfigFolder(); err != nil {
			w.toast("open failed: " + err.Error())
		} else {
			w.toast("opened config folder")
		}
	case actToggleDebug:
		on := !w.opts.debugEnabled()
		if err := w.opts.setDebug(on); err != nil {
			w.toast("debug toggle failed: " + err.Error())
		} else if on {
			w.toast("debug mode on (live; saved)")
		} else {
			w.toast("debug mode off (live; saved)")
		}
		w.lastKey = ""
		w.refresh(true)
	case actToggleLogs:
		w.logsOpen = !w.logsOpen
		w.lastKey = ""
		plan := w.renderer.layout(uiRenderState{
			opts:      w.opts,
			logsOpen:  w.logsOpen,
			debugOn:   w.opts.debugEnabled(),
			statusMsg: w.statusMsg,
			now:       time.Now(),
		}, w.width, 0)
		w.setSizeHints(winMinW, plan.minH)
		w.refresh(true)
		if w.logsOpen {
			// Open with a comfortable default log area, capped to the
			// available screen height. Configure the real X11 window
			// after the immediate redraw so it wins over the render's
			// minimum-height request, and the log pane becomes visible
			// even when the window was previously very short.
			target := plan.height
			if maxH := int(w.screen.HeightInPixels) - 80; maxH > 0 && target > maxH {
				if maxH < plan.minH {
					maxH = plan.minH
				}
				target = maxH
			}
			if w.height < target {
				w.configureHeight(target)
			}
		} else if w.height != plan.minH {
			w.configureHeight(plan.minH)
		}
	case actShareExe:
		w.shareExe()
	}
}

func (w *x11Window) handleSelectionRequest(req xproto.SelectionRequestEvent) {
	refuse := func() {
		n := xproto.SelectionNotifyEvent{
			Time: req.Time, Requestor: req.Requestor, Selection: req.Selection,
			Target: req.Target, Property: 0,
		}
		_ = xproto.SendEvent(w.conn, false, req.Requestor, xproto.EventMaskNoEvent, string(n.Bytes())).Check()
	}
	if req.Selection != w.atoms.clipboard || w.clipboard == "" {
		refuse()
		return
	}
	prop := req.Property
	if prop == 0 {
		prop = req.Target
	}
	var data []byte
	var typ xproto.Atom
	switch req.Target {
	case w.atoms.targets:
		data = make([]byte, 12)
		xgb.Put32(data[0:], uint32(w.atoms.utf8String))
		xgb.Put32(data[4:], uint32(w.atoms.stringAtom))
		xgb.Put32(data[8:], uint32(w.atoms.textAtom))
		typ = xproto.AtomAtom
	case w.atoms.utf8String, w.atoms.stringAtom, w.atoms.textAtom:
		data = []byte(w.clipboard)
		typ = req.Target
	default:
		refuse()
		return
	}
	_ = xproto.ChangePropertyChecked(w.conn, xproto.PropModeReplace,
		req.Requestor, prop, typ, 8, uint32(len(data)), data).Check()
	n := xproto.SelectionNotifyEvent{
		Time: req.Time, Requestor: req.Requestor, Selection: req.Selection,
		Target: req.Target, Property: prop,
	}
	_ = xproto.SendEvent(w.conn, false, req.Requestor, xproto.EventMaskNoEvent, string(n.Bytes())).Check()
}

func (w *x11Window) refresh(force bool) {
	if !w.visible {
		return
	}
	state, detail := "", ""
	if w.opts.LinkStatus != nil {
		state, detail = w.opts.LinkStatus()
	}
	lines := []string(nil)
	if w.logsOpen {
		lines = logLines()
	}
	key := fmt.Sprintf("%d|%d|%v|%v|%s|%s|%s|%s", w.width, w.height, w.logsOpen, w.opts.debugEnabled(),
		w.statusMsg, state, detail, strings.Join(lines, "\n"))
	if !force && key == w.lastKey {
		return
	}
	w.lastKey = key
	st := uiRenderState{
		opts:      w.opts,
		logsOpen:  w.logsOpen,
		logs:      lines,
		debugOn:   w.opts.debugEnabled(),
		statusMsg: w.statusMsg,
		now:       time.Now(),
	}
	img, zones, minH := w.renderer.draw(st, w.width, w.height)
	w.zones = zones
	b := img.Bounds()
	nw, nh := b.Dx(), b.Dy()
	if minH != w.minH {
		w.minH = minH
		w.setSizeHints(winMinW, minH)
	}
	// Only grow/clamp the real window when the layout needs more room
	// (narrow wrap or a log pane below its minimum). Never shrink here:
	// shrinking while the WM is handling an interactive drag causes
	// configure fights and flicker; autoFitHeight does the final snap.
	if nw != w.width || nh != w.height {
		xproto.ConfigureWindow(w.conn, w.wid,
			xproto.ConfigWindowWidth|xproto.ConfigWindowHeight,
			[]uint32{uint32(nw), uint32(nh)})
	}
	w.blit(img)
}

func (w *x11Window) ensureBacking(ww, hh int) xproto.Pixmap {
	if w.back != 0 && w.backW >= ww && w.backH >= hh {
		return w.back
	}
	if w.back != 0 {
		_ = xproto.FreePixmapChecked(w.conn, w.back).Check()
		w.back = 0
	}
	pid, err := xproto.NewPixmapId(w.conn)
	if err != nil {
		return 0
	}
	if err := xproto.CreatePixmapChecked(w.conn, w.screen.RootDepth, pid,
		xproto.Drawable(w.wid), uint16(ww), uint16(hh)).Check(); err != nil {
		return 0
	}
	w.back, w.backW, w.backH = pid, ww, hh
	return pid
}

func (w *x11Window) blit(img *image.RGBA) {
	b := img.Bounds()
	ww, hh := b.Dx(), b.Dy()
	const bpp = 4
	buf := make([]byte, ww*hh*bpp)
	lsb := xproto.Setup(w.conn).ImageByteOrder == xproto.ImageOrderLSBFirst
	off := 0
	for y := 0; y < hh; y++ {
		rowOff := (b.Min.Y - img.Rect.Min.Y + y) * img.Stride
		src := img.Pix[rowOff+(b.Min.X-img.Rect.Min.X)*bpp:]
		for x := 0; x < ww; x++ {
			si := x * bpp
			r8, g8, b8 := src[si], src[si+1], src[si+2]
			if lsb {
				buf[off] = b8
				buf[off+1] = g8
				buf[off+2] = r8
				buf[off+3] = 0xff
			} else {
				buf[off] = 0xff
				buf[off+1] = r8
				buf[off+2] = g8
				buf[off+3] = b8
			}
			off += bpp
		}
	}
	// Draw into an off-screen pixmap and copy it to the window in one
	// CopyArea request, so resize redraws never show half-uploaded bands.
	dst := xproto.Drawable(w.wid)
	if pid := w.ensureBacking(ww, hh); pid != 0 {
		dst = xproto.Drawable(pid)
	}
	// The core X11 PutImage request length is a 16-bit count of 4-byte
	// units (max ~256 KiB), so upload in horizontal bands instead.
	const maxPutImage = 255 * 1024 // safely below the 65535*4 request-size cap
	rowBytes := ww * bpp
	maxRows := maxPutImage / rowBytes
	if maxRows < 1 {
		maxRows = 1
	}
	for y0 := 0; y0 < hh; y0 += maxRows {
		rows := maxRows
		if y0+rows > hh {
			rows = hh - y0
		}
		start := y0 * rowBytes
		end := start + rows*rowBytes
		// Unchecked requests pipeline all bands without a round-trip per
		// band; the single CopyArea below publishes the finished frame.
		xproto.PutImage(w.conn, xproto.ImageFormatZPixmap, dst, w.gc,
			uint16(ww), uint16(rows), 0, int16(y0), 0,
			w.screen.RootDepth, buf[start:end])
	}
	if dst != xproto.Drawable(w.wid) {
		xproto.CopyArea(w.conn, dst, xproto.Drawable(w.wid), w.gc,
			0, 0, 0, 0, uint16(ww), uint16(hh))
	}
}

func (w *x11Window) close() {
	w.closeOnce.Do(func() {
		done := make(chan struct{})
		select {
		case w.cmdCh <- func() {
			if w.back != 0 {
				_ = xproto.FreePixmapChecked(w.conn, w.back).Check()
				w.back = 0
			}
			xproto.DestroyWindow(w.conn, w.wid)
			w.conn.Sync()
			close(done)
		}:
			select {
			case <-done:
			case <-time.After(500 * time.Millisecond):
			}
		case <-w.done:
		}
		w.stopDone()
		w.conn.Close()
		w.renderer.close()
	})
}

var _ = os.Getpid
