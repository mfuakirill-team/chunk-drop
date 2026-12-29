//go:build windows

package gui

import (
	"fmt"
	"image"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowClassName = "ChunkDropEngineWindow"

	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsThickFrame  = 0x00040000
	wsVisible     = 0x10000000
	wsChild       = 0x40000000
	wsClipSibling = 0x04000000

	swHide    = 0
	swShow    = 5
	swRestore = 9

	wmDestroy       = 0x0002
	wmSize          = 0x0005
	wmPaint         = 0x000F
	wmClose         = 0x0010
	wmEraseBkgnd    = 0x0014
	wmGetMinMaxInfo = 0x0024
	wmTimer         = 0x0113
	wmLButtonDown   = 0x0201
	wmExitSizeMove  = 0x0232
	wmLButtonUp     = 0x0202
	wmLButtonDbl    = 0x0203
	wmRButtonUp     = 0x0205
	wmContextMenu   = 0x007B
	wmNull          = 0x0000

	wmAppShow  = 0x800A
	wmAppClose = 0x800B
	wmTrayMsg  = 0x8001

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004
	nimAdd     = 0
	nimDelete  = 2

	mfString     = 0x00000000
	mfSeparator  = 0x00000800
	tpmRightBtn  = 0x00000002
	tpmBottom    = 0x00000020
	tpmReturnCmd = 0x00000100

	menuCmdOpenWindow    = 2001
	menuCmdOpenDashboard = 2002
	menuCmdOpenSync      = 2003
	menuCmdOpenConfig    = 2004
	menuCmdQuit          = 2005

	gmemMoveable  = 0x0002
	cfUnicodeText = 13
)

var (
	modUser32  = windows.NewLazySystemDLL("user32.dll")
	modGdi32   = windows.NewLazySystemDLL("gdi32.dll")
	modShell32 = windows.NewLazySystemDLL("shell32.dll")

	procRegisterClassExW    = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW     = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW      = modUser32.NewProc("DefWindowProcW")
	procGetMessageW         = modUser32.NewProc("GetMessageW")
	procTranslateMessage    = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW    = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage     = modUser32.NewProc("PostQuitMessage")
	procShowWindow          = modUser32.NewProc("ShowWindow")
	procUpdateWindow        = modUser32.NewProc("UpdateWindow")
	procDestroyWindow       = modUser32.NewProc("DestroyWindow")
	procMoveWindow          = modUser32.NewProc("MoveWindow")
	procSendMessageW        = modUser32.NewProc("SendMessageW")
	procLoadCursorW         = modUser32.NewProc("LoadCursorW")
	procLoadIconW           = modUser32.NewProc("LoadIconW")
	procCreateIconFromRes   = modUser32.NewProc("CreateIconFromResourceEx")
	procFindWindowW         = modUser32.NewProc("FindWindowW")
	procSetForegroundWindow = modUser32.NewProc("SetForegroundWindow")
	procCreatePopupMenu     = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW         = modUser32.NewProc("AppendMenuW")
	procDestroyMenu         = modUser32.NewProc("DestroyMenu")
	procTrackPopupMenu      = modUser32.NewProc("TrackPopupMenu")
	procGetCursorPos        = modUser32.NewProc("GetCursorPos")
	procSetTimer            = modUser32.NewProc("SetTimer")
	procKillTimer           = modUser32.NewProc("KillTimer")
	procPostMessageW        = modUser32.NewProc("PostMessageW")
	procGetSystemMetrics    = modUser32.NewProc("GetSystemMetrics")
	procAdjustWindowRectEx  = modUser32.NewProc("AdjustWindowRectEx")
	procGetWindowRect       = modUser32.NewProc("GetWindowRect")
	procBeginPaint          = modUser32.NewProc("BeginPaint")
	procEndPaint            = modUser32.NewProc("EndPaint")
	procInvalidateRect      = modUser32.NewProc("InvalidateRect")
	procOpenClipboard       = modUser32.NewProc("OpenClipboard")
	procEmptyClipboard      = modUser32.NewProc("EmptyClipboard")
	procSetClipboardData    = modUser32.NewProc("SetClipboardData")
	procCloseClipboard      = modUser32.NewProc("CloseClipboard")
	procSetDIBitsToDevice   = modGdi32.NewProc("SetDIBitsToDevice")
	procCreateSolidBrush    = modGdi32.NewProc("CreateSolidBrush")
	procDeleteObject        = modGdi32.NewProc("DeleteObject")
	procGlobalAlloc         = modKernel32.NewProc("GlobalAlloc")
	procGlobalLock          = modKernel32.NewProc("GlobalLock")
	procGlobalUnlock        = modKernel32.NewProc("GlobalUnlock")
	procGlobalFree          = modKernel32.NewProc("GlobalFree")
	procShellNotifyIconW    = modShell32.NewProc("Shell_NotifyIconW")

	procGetModuleHandleW = modKernel32.NewProc("GetModuleHandleW")

	winWndProc = windows.NewCallback(windowsWndProc)
)

type wndClassExW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

type winRect struct {
	Left, Top, Right, Bottom int32
}

type winPoint struct {
	X, Y int32
}

type minMaxInfo struct {
	PtReserved    winPoint
	PtMaxSize     winPoint
	PtMaxPosition winPoint
	PtMinTrack    winPoint
	PtMaxTrack    winPoint
}

type paintStruct struct {
	Hdc             uintptr
	RcPaint         winRect
	FErase          int32
	RcPaintReserved winRect
	FRestore        int32
	FIncUpdate      int32
	RGBReserved     [32]byte
}

type bitmapInfoHeader struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type msgStruct struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      winPoint
}

type notifyIconData struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DWState          uint32
	DWStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         windows.GUID
	HBalloonIcon     uintptr
}

type winApp struct {
	opts     Options
	hwnd     uintptr
	icon     uintptr
	brush    uintptr
	style    uint32
	inst     uintptr
	ready    chan error
	closed   chan struct{}
	closeOn  sync.Once
	renderer *uiRenderer

	frame  *image.RGBA
	zones  []zone
	dib    []byte
	dibW   int
	dibH   int
	width  int
	height int
	minH   int

	logsOpen  bool
	visible   bool
	trayAdded bool
	trayData  notifyIconData

	statusMsg   string
	statusUntil time.Time
	lastKey     string

	mu          sync.Mutex
	pendingShow bool
}

// App is the running desktop surface (tray icon + control window).
type App struct{ a *winApp }

// Start creates the control window and tray icon on a dedicated UI
// thread and returns once the window exists. If Explorer's tray is not
// available the window itself is shown instead.
func Start(opts Options) (*App, error) {
	a := &winApp{
		opts:   opts,
		ready:  make(chan error, 1),
		closed: make(chan struct{}),
	}
	go a.threadMain()
	if err := <-a.ready; err != nil {
		return nil, err
	}
	return &App{a: a}, nil
}

// Show raises and activates the control window (thread-safe).
func (a *App) Show() {
	if a != nil && a.a != nil {
		a.a.Show()
	}
}

// Close destroys the window and removes the tray icon.
func (a *App) Close() {
	if a == nil || a.a == nil {
		return
	}
	a.a.Close()
}

func (a *winApp) Show() {
	a.mu.Lock()
	a.pendingShow = true
	hwnd := a.hwnd
	a.mu.Unlock()
	if hwnd != 0 {
		_, _, _ = procPostMessageW.Call(hwnd, wmAppShow, 0, 0)
	}
}

func (a *winApp) Close() {
	a.closeOn.Do(func() {
		hwnd := a.hwnd
		if hwnd != 0 {
			_, _, _ = procPostMessageW.Call(hwnd, wmAppClose, 0, 0)
		}
		select {
		case <-a.closed:
		case <-time.After(2 * time.Second):
		}
		if a.renderer != nil {
			a.renderer.close()
		}
	})
}

func (a *winApp) threadMain() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if err := a.create(); err != nil {
		a.ready <- err
		return
	}
	a.ready <- nil
	var m msgStruct
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		_, _, _ = procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		_, _, _ = procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
		runtime.KeepAlive(&m)
	}
	close(a.closed)
}

func showWindow(hwnd uintptr, cmd int32) {
	_, _, _ = procShowWindow.Call(hwnd, uintptr(cmd))
}

func (a *winApp) loadIcon() uintptr {
	if len(iconPNG) > 0 {
		h, _, _ := procCreateIconFromRes.Call(uintptr(unsafe.Pointer(&iconPNG[0])),
			uintptr(len(iconPNG)), 1, 0x00030000, 0, 0, 0)
		if h != 0 {
			return h
		}
	}
	h, _, _ := procLoadIconW.Call(0, 32512) // IDI_APPLICATION
	return h
}

func (a *winApp) uiState() uiRenderState {
	var lines []string
	if a.logsOpen {
		lines = logLines()
	}
	return uiRenderState{
		opts:      &a.opts,
		logsOpen:  a.logsOpen,
		logs:      lines,
		debugOn:   a.opts.debugEnabled(),
		statusMsg: a.statusMsg,
		now:       time.Now(),
	}
}

func (a *winApp) stateKey(st uiRenderState) string {
	state, detail := "", ""
	if a.opts.LinkStatus != nil {
		state, detail = a.opts.LinkStatus()
	}
	return fmt.Sprintf("%d|%d|%v|%v|%s|%s|%s|%s",
		a.width, a.height, st.logsOpen, st.debugOn, st.statusMsg,
		state, detail, strings.Join(st.logs, "\n"))
}

func (a *winApp) create() error {
	renderer, err := newUIRenderer()
	if err != nil {
		return fmt.Errorf("fonts: %w", err)
	}
	a.renderer = renderer

	a.inst, _, _ = procGetModuleHandleW.Call(0)
	a.icon = a.loadIcon()
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW
	a.brush, _, _ = procCreateSolidBrush.Call(0x00fbf6f4)

	clsName, _ := windows.UTF16PtrFromString(windowClassName)
	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   winWndProc,
		HInstance:     a.inst,
		HIcon:         a.icon,
		HCursor:       cursor,
		HbrBackground: a.brush,
		LpszClassName: clsName,
		HIconSm:       a.icon,
	}
	atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	runtime.KeepAlive(clsName)
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW: %v", regErr)
	}

	a.style = wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox | wsThickFrame | wsClipSibling
	screenW, _, _ := procGetSystemMetrics.Call(0)
	screenH, _, _ := procGetSystemMetrics.Call(1)

	a.width = initialWindowWidth(int(screenW))
	initial, zones, minH := a.renderer.draw(a.uiState(), a.width, 0)
	a.minH = minH
	a.width = initial.Bounds().Dx()
	a.height = initial.Bounds().Dy()
	a.setFrame(initial, zones)

	ow, oh := a.outerSize(a.width, a.height)
	x := (int(screenW) - ow) / 2
	y := (int(screenH) - oh) / 2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	title, _ := windows.UTF16PtrFromString("ChunkDrop Engine")
	hwnd, _, createErr := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(clsName)),
		uintptr(unsafe.Pointer(title)),
		uintptr(a.style),
		uintptr(x), uintptr(y), uintptr(ow), uintptr(oh),
		0, 0, a.inst, 0)
	runtime.KeepAlive(clsName)
	runtime.KeepAlive(title)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %v", createErr)
	}
	a.hwnd = hwnd
	activeWin = a

	nid := notifyIconData{
		CbSize:           uint32(unsafe.Sizeof(notifyIconData{})),
		HWnd:             hwnd,
		UID:              1,
		UFlags:           nifMessage | nifIcon | nifTip,
		UCallbackMessage: wmTrayMsg,
		HIcon:            a.icon,
	}
	if tip, err := windows.UTF16FromString(a.opts.DashboardURL); err == nil {
		if len(tip) > len(nid.SzTip) {
			tip = tip[:len(nid.SzTip)-1]
		}
		copy(nid.SzTip[:], tip)
	}
	ok, _, _ := procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	runtime.KeepAlive(&nid)
	if ok != 0 {
		a.trayAdded = true
		a.trayData = nid
	}

	_, _, _ = procSetTimer.Call(hwnd, 1, 500, 0)
	if a.opts.ShowWindow || !a.trayAdded {
		a.visible = true
		showWindow(hwnd, swShow)
		_, _, _ = procUpdateWindow.Call(hwnd)
		a.refresh(true)
	} else {
		a.visible = false
	}
	return nil
}

func (a *winApp) outerSize(clientW, clientH int) (int, int) {
	rc := winRect{Left: 0, Top: 0, Right: int32(clientW), Bottom: int32(clientH)}
	ok, _, _ := procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), uintptr(a.style), 0, 0)
	runtime.KeepAlive(&rc)
	if ok == 0 {
		return clientW + 16, clientH + 39
	}
	return int(rc.Right - rc.Left), int(rc.Bottom - rc.Top)
}

func (a *winApp) resizeClient(w, h int) {
	if w < winMinW {
		w = winMinW
	}
	if h < 1 {
		h = 1
	}
	ow, oh := a.outerSize(w, h)
	var rc winRect
	_, _, _ = procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc)))
	runtime.KeepAlive(&rc)
	_, _, _ = procMoveWindow.Call(a.hwnd,
		uintptr(rc.Left), uintptr(rc.Top), uintptr(ow), uintptr(oh), 1)
}

func (a *winApp) setFrame(img *image.RGBA, zones []zone) {
	if img == nil {
		return
	}
	a.frame = img
	a.zones = zones
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		a.dib = nil
		a.dibW, a.dibH = 0, 0
		return
	}
	dib := make([]byte, w*h*4)
	for y := 0; y < h; y++ {
		src := img.Pix[y*img.Stride:]
		dst := dib[y*w*4:]
		for x := 0; x < w; x++ {
			si := x * 4
			di := x * 4
			dst[di] = src[si+2]
			dst[di+1] = src[si+1]
			dst[di+2] = src[si]
			dst[di+3] = 0xff
		}
	}
	a.dib = dib
	a.dibW, a.dibH = w, h
}

func (a *winApp) paint(hdc uintptr) {
	if len(a.dib) == 0 || a.dibW <= 0 || a.dibH <= 0 {
		return
	}
	bmi := bitmapInfoHeader{
		BiSize:        40,
		BiWidth:       int32(a.dibW),
		BiHeight:      -int32(a.dibH), // top-down DIB
		BiPlanes:      1,
		BiBitCount:    32,
		BiCompression: 0, // BI_RGB
	}
	_, _, _ = procSetDIBitsToDevice.Call(hdc,
		0, 0, uintptr(a.dibW), uintptr(a.dibH),
		0, 0, 0, uintptr(a.dibH),
		uintptr(unsafe.Pointer(&a.dib[0])),
		uintptr(unsafe.Pointer(&bmi)), 0)
	runtime.KeepAlive(a.dib)
	runtime.KeepAlive(&bmi)
}

func (a *winApp) refresh(force bool) {
	if a.hwnd == 0 || !a.visible {
		return
	}
	if a.statusMsg != "" && !a.statusUntil.IsZero() && time.Now().After(a.statusUntil) {
		a.statusMsg = ""
		a.statusUntil = time.Time{}
		force = true
	}
	st := a.uiState()
	key := a.stateKey(st)
	if !force && key == a.lastKey {
		return
	}
	a.lastKey = key
	img, zones, minH := a.renderer.draw(st, a.width, a.height)
	a.setFrame(img, zones)
	if minH != a.minH {
		a.minH = minH
	}
	b := img.Bounds()
	if b.Dx() != a.width || b.Dy() != a.height {
		a.width, a.height = b.Dx(), b.Dy()
		a.resizeClient(a.width, a.height)
	}
	_, _, _ = procInvalidateRect.Call(a.hwnd, 0, 0)
	_, _, _ = procUpdateWindow.Call(a.hwnd)
}

func (a *winApp) autoFitHeight() {
	if !a.visible {
		return
	}
	plan := a.renderer.layout(a.uiState(), a.width, a.height)
	a.minH = plan.minH
	target := plan.minH
	if a.logsOpen {
		if a.height >= target {
			return
		}
	} else if a.height == target {
		return
	}
	a.height = target
	a.resizeClient(a.width, target)
	a.refresh(true)
}

func (a *winApp) toggleLogs() {
	a.logsOpen = !a.logsOpen
	a.lastKey = ""
	plan := a.renderer.layout(a.uiState(), a.width, 0)
	a.minH = plan.minH
	targetH := plan.minH
	if a.logsOpen {
		targetH = plan.height
		screenH, _, _ := procGetSystemMetrics.Call(1)
		if maxH := int(screenH) - 80; maxH > 0 && targetH > maxH {
			if maxH < plan.minH {
				maxH = plan.minH
			}
			targetH = maxH
		}
		if a.height >= targetH {
			targetH = a.height
		}
	}
	if targetH != a.height {
		a.width = plan.width
		a.height = targetH
		a.resizeClient(a.width, a.height)
	}
	a.refresh(true)
}

func (a *winApp) setClipboard(text string) bool {
	if a.hwnd == 0 {
		return false
	}
	utf, err := windows.UTF16FromString(text)
	if err != nil {
		return false
	}
	if r, _, _ := procOpenClipboard.Call(a.hwnd); r == 0 {
		return false
	}
	defer func() { _, _, _ = procCloseClipboard.Call() }()
	_, _, _ = procEmptyClipboard.Call()
	h, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(len(utf)*2))
	if h == 0 {
		return false
	}
	p, _, _ := procGlobalLock.Call(h)
	if p == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return false
	}
	ptr := *(*unsafe.Pointer)(unsafe.Pointer(&p))
	dst := unsafe.Slice((*uint16)(ptr), len(utf))
	copy(dst, utf)
	_, _, _ = procGlobalUnlock.Call(h)
	runtime.KeepAlive(utf)
	if r, _, _ := procSetClipboardData.Call(cfUnicodeText, h); r == 0 {
		_, _, _ = procGlobalFree.Call(h)
		return false
	}
	return true
}

func (a *winApp) toast(msg string) {
	a.statusMsg = msg
	a.statusUntil = time.Now().Add(4 * time.Second)
	a.lastKey = ""
	a.refresh(true)
}

func (a *winApp) dispatch(act action) {
	switch act {
	case actOpenDashboard:
		a.openDashboard()
	case actCopyDashboard:
		if a.setClipboard(a.opts.DashboardURL) {
			a.toast("copied dashboard address")
		} else {
			a.toast("copy failed: clipboard unavailable")
		}
	case actOpenSync:
		a.openSync()
	case actOpenConfig:
		a.openConfig()
	case actToggleDebug:
		on := !a.opts.debugEnabled()
		if err := a.opts.setDebug(on); err != nil {
			a.toast("debug toggle failed: " + err.Error())
		} else if on {
			a.toast("debug mode on (live; saved)")
		} else {
			a.toast("debug mode off (live; saved)")
		}
		a.lastKey = ""
		a.refresh(true)
	case actToggleLogs:
		a.toggleLogs()
	case actShareExe:
		a.shareExe()
	}
}

func (a *winApp) openDashboard() {
	if err := a.opts.openURL(a.opts.DashboardURL); err != nil {
		a.toast("open failed: " + err.Error())
	} else {
		a.toast("opened dashboard in browser")
	}
}

func (a *winApp) openSync() {
	if err := a.opts.openFolder(a.opts.SyncDir); err != nil {
		a.toast("open failed: " + err.Error())
	} else {
		a.toast("opened sync folder")
	}
}

func (a *winApp) openConfig() {
	if err := a.opts.openConfigFolder(); err != nil {
		a.toast("open failed: " + err.Error())
	} else {
		a.toast("opened config folder")
	}
}

func (a *winApp) onMenuCommand(id int) {
	switch id {
	case menuCmdOpenWindow:
		a.showLocal()
	case menuCmdOpenDashboard:
		a.openDashboard()
	case menuCmdOpenSync:
		a.openSync()
	case menuCmdOpenConfig:
		a.openConfig()
	case menuCmdQuit:
		go a.opts.quit()
	}
}

func (a *winApp) showLocal() {
	a.visible = true
	showWindow(a.hwnd, swRestore)
	_, _, _ = procSetForegroundWindow.Call(a.hwnd)
	a.lastKey = ""
	a.refresh(true)
}

func (a *winApp) showTrayMenu() {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	items := []struct {
		id    uintptr
		label string
	}{
		{menuCmdOpenWindow, "Open window"},
		{menuCmdOpenDashboard, "Open dashboard"},
		{menuCmdOpenSync, "Open sync folder"},
		{menuCmdOpenConfig, "Open config folder"},
		{0, ""},
		{menuCmdQuit, "Quit"},
	}
	for _, it := range items {
		if it.label == "" {
			_, _, _ = procAppendMenuW.Call(menu, mfSeparator, 0, 0)
			continue
		}
		p, _ := windows.UTF16PtrFromString(it.label)
		_, _, _ = procAppendMenuW.Call(menu, mfString, it.id, uintptr(unsafe.Pointer(p)))
		runtime.KeepAlive(p)
	}
	var pt winPoint
	_, _, _ = procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	runtime.KeepAlive(&pt)
	_, _, _ = procSetForegroundWindow.Call(a.hwnd)
	cmd, _, _ := procTrackPopupMenu.Call(menu,
		tpmRightBtn|tpmReturnCmd|tpmBottom,
		uintptr(pt.X), uintptr(pt.Y), 0, a.hwnd, 0)
	_, _, _ = procPostMessageW.Call(a.hwnd, wmNull, 0, 0)
	if cmd != 0 {
		a.onMenuCommand(int(cmd))
	}
}

func (a *winApp) removeTray() {
	if !a.trayAdded {
		return
	}
	a.trayAdded = false
	_, _, _ = procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&a.trayData)))
	runtime.KeepAlive(&a.trayData)
}

func (a *winApp) handle(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch uint32(msg) {
	case wmPaint:
		var ps paintStruct
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		if hdc != 0 {
			a.paint(hdc)
			_, _, _ = procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		}
		runtime.KeepAlive(&ps)
		return 0
	case wmEraseBkgnd:
		return 1
	case wmSize:
		w := int(uint16(lparam))
		h := int(uint16(lparam >> 16))
		if w > 0 && h > 0 && (w != a.width || h != a.height) {
			a.width, a.height = w, h
			if a.visible {
				a.refresh(true)
			}
		}
		return 0
	case wmGetMinMaxInfo:
		if lparam != 0 {
			minH := a.minH
			if minH < 1 {
				minH = 1
			}
			ow, oh := a.outerSize(winMinW, minH)
			lp := lparam
			ptr := *(*unsafe.Pointer)(unsafe.Pointer(&lp))
			mmi := (*minMaxInfo)(ptr)
			mmi.PtMinTrack.X = int32(ow)
			mmi.PtMinTrack.Y = int32(oh)
			runtime.KeepAlive(mmi)
		}
		return 0
	case wmExitSizeMove:
		a.autoFitHeight()
		return 0
	case wmLButtonDown:
		x := int(uint16(lparam))
		y := int(uint16(lparam >> 16))
		for _, z := range a.zones {
			if x >= z.x && x < z.x+z.w && y >= z.y && y < z.y+z.h {
				a.dispatch(z.act)
				return 0
			}
		}
		return 0
	case wmTimer:
		if wparam == 1 {
			a.refresh(false)
		}
		return 0
	case wmClose:
		if a.trayAdded {
			showWindow(hwnd, swHide)
			a.visible = false
		} else if a.opts.OnQuit != nil {
			a.opts.quit()
		} else {
			_, _, _ = procDestroyWindow.Call(hwnd)
		}
		return 0
	case wmDestroy:
		a.removeTray()
		_, _, _ = procKillTimer.Call(hwnd, 1)
		_, _, _ = procPostQuitMessage.Call(0)
		return 0
	case wmAppShow:
		a.mu.Lock()
		a.pendingShow = false
		a.mu.Unlock()
		a.showLocal()
		return 0
	case wmAppClose:
		_, _, _ = procDestroyWindow.Call(hwnd)
		return 0
	case wmTrayMsg:
		switch uint32(lparam) {
		case wmLButtonUp, wmLButtonDbl:
			a.showLocal()
		case wmRButtonUp, wmContextMenu:
			a.showTrayMenu()
		}
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

var activeWin *winApp

func windowsWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	if activeWin == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	return activeWin.handle(hwnd, msg, wparam, lparam)
}
