//go:build windows

package gui

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	windowClassName = "ChunkDropEngineWindow"

	winClientW     = 660
	winClientCollH = 342
	winClientExpH  = 596

	wsOverlapped  = 0x00000000
	wsCaption     = 0x00C00000
	wsSysMenu     = 0x00080000
	wsMinimizeBox = 0x00020000
	wsVisible     = 0x10000000
	wsChild       = 0x40000000
	wsClipSibling = 0x04000000
	wsVScroll     = 0x00200000
	wsBorder      = 0x00800000

	esMultiline   = 0x0004
	esAutoVScroll = 0x0040
	esAutoHScroll = 0x0080
	esReadOnly    = 0x0800

	bsPushButton   = 0x0000
	bsAutoCheckBox = 0x0003

	swHide    = 0
	swShow    = 5
	swRestore = 9

	wmClose    = 0x0010
	wmDestroy  = 0x0002
	wmCommand  = 0x0111
	wmTimer    = 0x0113
	wmSetFont  = 0x0030
	wmNull     = 0x0000
	wmVScroll  = 0x0115
	bmGetCheck = 0x00F0
	bmSetCheck = 0x00F1
	emSetSel   = 0x00B1
	wmCopy     = 0x0301

	wmAppShow  = 0x800A
	wmAppClose = 0x800B
	wmTrayMsg  = 0x8001

	wmLButtonUp   = 0x0202
	wmLButtonDbl  = 0x0203
	wmRButtonUp   = 0x0205
	wmContextMenu = 0x007B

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

	ctlStatus      = 1001
	ctlDashLabel   = 1002
	ctlDashEdit    = 1003
	ctlOpenDash    = 1004
	ctlCopyDash    = 1005
	ctlSyncLabel   = 1006
	ctlSyncEdit    = 1007
	ctlOpenSync    = 1008
	ctlConfigLabel = 1009
	ctlConfigEdit  = 1010
	ctlOpenConfig  = 1011
	ctlDebug       = 1012
	ctlDebugHint   = 1013
	ctlLogsBtn     = 1014
	ctlLogPath     = 1015
	ctlLogsEdit    = 1016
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
	procSetWindowTextW      = modUser32.NewProc("SetWindowTextW")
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
	procGetStockObject      = modGdi32.NewProc("GetStockObject")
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
	opts    Options
	hwnd    uintptr
	icon    uintptr
	font    uintptr
	style   uint32
	inst    uintptr
	ready   chan error
	closed  chan struct{}
	closeOn sync.Once

	controls  map[int]uintptr
	logsOpen  bool
	visible   bool
	trayAdded bool
	trayData  notifyIconData

	statusMsg   string
	statusUntil time.Time
	lastStatus  string
	lastLogs    string
	lastDebug   bool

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
		opts:     opts,
		ready:    make(chan error, 1),
		closed:   make(chan struct{}),
		controls: make(map[int]uintptr),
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

func setWindowText(hwnd uintptr, text string) {
	if hwnd == 0 {
		return
	}
	p, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	_, _, _ = procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(p)))
	runtime.KeepAlive(p)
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

func (a *winApp) create() error {
	a.inst, _, _ = procGetModuleHandleW.Call(0)
	a.font, _, _ = procGetStockObject.Call(17) // DEFAULT_GUI_FONT
	a.icon = a.loadIcon()
	cursor, _, _ := procLoadCursorW.Call(0, 32512) // IDC_ARROW

	clsName, _ := windows.UTF16PtrFromString(windowClassName)
	wc := wndClassExW{
		CbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		LpfnWndProc:   winWndProc,
		HInstance:     a.inst,
		HIcon:         a.icon,
		HCursor:       cursor,
		HbrBackground: 16, // COLOR_BTNFACE + 1
		LpszClassName: clsName,
		HIconSm:       a.icon,
	}
	atom, _, regErr := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	runtime.KeepAlive(clsName)
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW: %v", regErr)
	}

	a.style = wsOverlapped | wsCaption | wsSysMenu | wsMinimizeBox | wsClipSibling
	ow, oh := a.outerSize(winClientCollH)
	screenW, _, _ := procGetSystemMetrics.Call(0)
	screenH, _, _ := procGetSystemMetrics.Call(1)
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

	if err := a.createControls(); err != nil {
		return err
	}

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

func (a *winApp) outerSize(clientH int) (int, int) {
	rc := winRect{Left: 0, Top: 0, Right: winClientW, Bottom: int32(clientH)}
	ok, _, _ := procAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)), uintptr(a.style), 0, 0)
	runtime.KeepAlive(&rc)
	if ok == 0 {
		return winClientW + 16, clientH + 39
	}
	return int(rc.Right - rc.Left), int(rc.Bottom - rc.Top)
}

func (a *winApp) createControl(class, text string, style uint32, x, y, w, h, id int) uintptr {
	cls, _ := windows.UTF16PtrFromString(class)
	txt, _ := windows.UTF16PtrFromString(text)
	r, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(cls)),
		uintptr(unsafe.Pointer(txt)),
		uintptr(style|wsChild|wsVisible),
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		a.hwnd, uintptr(id), a.inst, 0)
	runtime.KeepAlive(cls)
	runtime.KeepAlive(txt)
	if r != 0 && a.font != 0 {
		_, _, _ = procSendMessageW.Call(r, wmSetFont, a.font, 1)
	}
	a.controls[id] = r
	return r
}

func (a *winApp) createControls() error {
	const (
		sStatic = 0
		sEdit   = esReadOnly | esAutoHScroll | wsBorder
		sButton = bsPushButton
	)
	a.createControl("STATIC", "ChunkDrop Engine", sStatic, 18, 14, 624, 22, ctlStatus)
	a.createControl("STATIC", "DASHBOARD", sStatic, 18, 48, 300, 16, ctlDashLabel)
	a.createControl("EDIT", a.opts.DashboardURL, sEdit, 18, 68, 436, 24, ctlDashEdit)
	a.createControl("BUTTON", "Open", sButton, 462, 66, 78, 26, ctlOpenDash)
	a.createControl("BUTTON", "Copy", sButton, 548, 66, 94, 26, ctlCopyDash)

	a.createControl("STATIC", "SYNC FOLDER", sStatic, 18, 108, 300, 16, ctlSyncLabel)
	syncDir := a.opts.SyncDir
	if syncDir == "" {
		syncDir = "unavailable"
	}
	a.createControl("EDIT", syncDir, sEdit, 18, 128, 514, 24, ctlSyncEdit)
	a.createControl("BUTTON", "Open", sButton, 540, 126, 102, 26, ctlOpenSync)

	a.createControl("STATIC", "CONFIG FILE", sStatic, 18, 168, 300, 16, ctlConfigLabel)
	a.createControl("EDIT", a.opts.ConfigPath, sEdit, 18, 188, 514, 24, ctlConfigEdit)
	a.createControl("BUTTON", "Open", sButton, 540, 186, 102, 26, ctlOpenConfig)

	a.createControl("BUTTON", "Debug mode (verbose logs)", bsAutoCheckBox, 18, 224, 360, 20, ctlDebug)
	a.createControl("STATIC", "applies immediately — no restart; saved to engine.toml", sStatic, 38, 246, 420, 16, ctlDebugHint)

	a.createControl("BUTTON", "Show logs", sButton, 18, 278, 126, 28, ctlLogsBtn)
	logPath := a.opts.LogFile
	if logPath == "" {
		logPath = "(log file unavailable)"
	}
	a.createControl("STATIC", "log file: "+logPath, sStatic, 156, 284, 486, 18, ctlLogPath)

	logsStyle := uint32(esMultiline | esAutoVScroll | esReadOnly | wsBorder | wsVScroll)
	a.createControl("EDIT", "", logsStyle, 18, 314, 624, 240, ctlLogsEdit)
	if !a.logsOpen {
		showWindow(a.controls[ctlLogsEdit], swHide)
	}
	if a.controls[ctlStatus] == 0 || a.controls[ctlLogsEdit] == 0 {
		return fmt.Errorf("failed to create window controls")
	}
	return nil
}

func (a *winApp) toast(msg string) {
	a.statusMsg = msg
	a.statusUntil = time.Now().Add(4 * time.Second)
	a.refresh(true)
}

func (a *winApp) refresh(force bool) {
	if a.hwnd == 0 || !a.visible {
		return
	}
	ver := strings.TrimSpace(a.opts.Version)
	if ver == "" {
		ver = "M1"
	}
	status := "ChunkDrop engine " + ver
	if ls := a.opts.linkStatus(); ls != "" {
		status += "   ·   Direct link: " + ls
	}
	if a.statusMsg != "" {
		if time.Now().Before(a.statusUntil) {
			status += "   ·   " + a.statusMsg
		} else {
			a.statusMsg = ""
		}
	}
	if force || status != a.lastStatus {
		setWindowText(a.controls[ctlStatus], status)
		a.lastStatus = status
	}

	dbg := a.opts.debugEnabled()
	if force || dbg != a.lastDebug {
		check := uintptr(0)
		if dbg {
			check = 1
		}
		_, _, _ = procSendMessageW.Call(a.controls[ctlDebug], bmSetCheck, check, 0)
		a.lastDebug = dbg
	}

	if a.logsOpen {
		lines := logLines()
		if len(lines) > 14 {
			lines = lines[len(lines)-14:]
		}
		txt := strings.Join(lines, "\r\n")
		if force || txt != a.lastLogs {
			edit := a.controls[ctlLogsEdit]
			setWindowText(edit, txt)
			_, _, _ = procSendMessageW.Call(edit, wmVScroll, 7, 0) // SB_BOTTOM
			a.lastLogs = txt
		}
	}
}

func (a *winApp) toggleLogs() {
	a.logsOpen = !a.logsOpen
	edit := a.controls[ctlLogsEdit]
	if a.logsOpen {
		setWindowText(a.controls[ctlLogsBtn], "Hide logs")
		showWindow(edit, swShow)
		a.lastLogs = "\x00force"
	} else {
		setWindowText(a.controls[ctlLogsBtn], "Show logs")
		showWindow(edit, swHide)
	}
	clientH := winClientCollH
	if a.logsOpen {
		clientH = winClientExpH
	}
	ow, oh := a.outerSize(clientH)
	var rc winRect
	_, _, _ = procGetWindowRect.Call(a.hwnd, uintptr(unsafe.Pointer(&rc)))
	runtime.KeepAlive(&rc)
	_, _, _ = procMoveWindow.Call(a.hwnd,
		uintptr(rc.Left), uintptr(rc.Top), uintptr(ow), uintptr(oh), 1)
	a.refresh(true)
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

func (a *winApp) copyDashboard() {
	edit := a.controls[ctlDashEdit]
	if edit == 0 {
		a.toast("copy failed: dashboard field unavailable")
		return
	}
	// Select the whole read-only URL field and let the edit control
	// place it on the clipboard (WM_COPY) — no manual HGLOBALs.
	_, _, _ = procSendMessageW.Call(edit, emSetSel, 0, 0xFFFFFFFF)
	_, _, _ = procSendMessageW.Call(edit, wmCopy, 0, 0)
	a.toast("copied dashboard address")
}

func (a *winApp) onCommand(id int) {
	switch id {
	case ctlOpenDash:
		a.openDashboard()
	case ctlCopyDash:
		a.copyDashboard()
	case ctlOpenSync:
		a.openSync()
	case ctlOpenConfig:
		a.openConfig()
	case ctlDebug:
		checked, _, _ := procSendMessageW.Call(a.controls[ctlDebug], bmGetCheck, 0, 0)
		on := checked == 1
		if err := a.opts.setDebug(on); err != nil {
			a.toast("debug toggle failed: " + err.Error())
			a.refresh(true)
		} else if on {
			a.toast("debug mode on (live; saved)")
		} else {
			a.toast("debug mode off (live; saved)")
		}
	case ctlLogsBtn:
		a.toggleLogs()
	}
}

func (a *winApp) onMenuCommand(id int) {
	switch id {
	case menuCmdOpenWindow:
		a.showLocal()
	case menuCmdOpenDashboard:
		go a.openDashboard()
	case menuCmdOpenSync:
		go a.openSync()
	case menuCmdOpenConfig:
		go a.openConfig()
	case menuCmdQuit:
		go a.opts.quit()
	}
}

func (a *winApp) showLocal() {
	a.visible = true
	showWindow(a.hwnd, swRestore)
	_, _, _ = procSetForegroundWindow.Call(a.hwnd)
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
	case wmCommand:
		id := int(wparam & 0xffff)
		notify := int((wparam >> 16) & 0xffff)
		if lparam != 0 && notify == 0 {
			a.onCommand(id)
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
