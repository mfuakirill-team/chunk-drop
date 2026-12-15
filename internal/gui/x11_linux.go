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
	lastKey     string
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

func (w *x11Window) setSizeHints(h int) {
	// WM_NORMAL_HINTS / WM_SIZE_HINTS: 18 CARD32 values.
	vals := make([]uint32, 18)
	vals[0] = 16 | 32 // PMinSize | PMaxSize
	vals[5] = winWidth
	vals[6] = uint32(h)
	vals[7] = winWidth
	vals[8] = uint32(h)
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
	w := &x11Window{
		conn:     conn,
		screen:   *screen,
		opts:     opts,
		renderer: renderer,
		evCh:     make(chan xEvent, 64),
		cmdCh:    make(chan func(), 16),
		done:     make(chan struct{}),
		width:    winWidth,
		height:   winCollapsedH,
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

	if err := xproto.CreateWindowChecked(conn, w.screen.RootDepth, wid, w.screen.Root,
		0, 0, uint16(winWidth), uint16(winCollapsedH), 0,
		xproto.WindowClassInputOutput, w.screen.RootVisual, 0, []uint32{}).Check(); err != nil {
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
	w.setSizeHints(winCollapsedH)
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
	}
	ev := xproto.ClientMessageEvent{
		Format: 32,
		Window: w.wid,
		Type:   w.atoms.netActiveWindow,
		Data:   xproto.ClientMessageDataUnion{Data32: []uint32{2, 0, 0, 0, 0}},
	}
	_ = xproto.SendEvent(w.conn, false, w.screen.Root,
		uint32(xproto.EventMaskSubstructureRedirect|xproto.EventMaskSubstructureNotify), string(ev.Bytes())).Check()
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
		h := winCollapsedH
		if w.logsOpen {
			h = winExpandedH
		}
		w.height = h
		w.setSizeHints(h)
		xproto.ConfigureWindow(w.conn, w.wid,
			xproto.ConfigWindowWidth|xproto.ConfigWindowHeight,
			[]uint32{winWidth, uint32(h)})
		w.lastKey = ""
		w.refresh(true)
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
	key := fmt.Sprintf("%v|%v|%s|%s|%s|%s", w.logsOpen, w.opts.debugEnabled(),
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
	img, zones := w.renderer.draw(st)
	w.zones = zones
	w.blit(img)
}

func (w *x11Window) blit(img *image.RGBA) {
	b := img.Bounds()
	ww, hh := b.Dx(), b.Dy()
	w.width, w.height = ww, hh
	buf := make([]byte, ww*hh*4)
	lsb := xproto.Setup(w.conn).ImageByteOrder == xproto.ImageOrderLSBFirst
	off := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := img.At(x, y).RGBA()
			r8, g8, b8 := byte(r>>8), byte(g>>8), byte(bl>>8)
			if lsb {
				buf[off] = b8
				buf[off+1] = g8
				buf[off+2] = r8
				buf[off+3] = 0
			} else {
				buf[off] = 0
				buf[off+1] = r8
				buf[off+2] = g8
				buf[off+3] = b8
			}
			off += 4
		}
	}
	_ = xproto.PutImageChecked(w.conn, xproto.ImageFormatZPixmap,
		xproto.Drawable(w.wid), w.gc, uint16(ww), uint16(hh),
		0, 0, 0, w.screen.RootDepth, buf).Check()
}

func (w *x11Window) close() {
	w.closeOnce.Do(func() {
		done := make(chan struct{})
		select {
		case w.cmdCh <- func() {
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
