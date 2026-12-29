package gui

import (
	"image"
	"image/color"
	stddraw "image/draw"
	"math"
	"strings"
	"time"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

const (
	winIdealW  = 620
	winMinW    = 340
	winPad     = 18
	winHeaderH = 66
	winFieldH  = 30
	winBtnH    = 30
	winLogsDef = 220
	winLogsMin = 110
)

type action string

const (
	actOpenDashboard action = "open-dashboard"
	actCopyDashboard action = "copy-dashboard"
	actOpenSync      action = "open-sync"
	actOpenConfig    action = "open-config"
	actToggleDebug   action = "toggle-debug"
	actToggleLogs    action = "toggle-logs"
	actShareExe      action = "share-exe"
)

type zone struct {
	x, y, w, h int
	act        action
}

type uiRenderState struct {
	opts       *Options
	logsOpen   bool
	logs       []string
	debugOn    bool
	statusMsg  string
	linkState  string
	linkDetail string
	now        time.Time
}

// initialWindowWidth picks the initial client width, leaving a margin on
// small screens and never going below the responsive minimum.
func initialWindowWidth(screenW int) int {
	w := winIdealW
	if screenW > 0 {
		if maxW := screenW - 80; maxW < w {
			w = maxW
		}
	}
	if w < winMinW {
		w = winMinW
	}
	return w
}

var (
	colBg           = color.RGBA{0xf4, 0xf6, 0xfb, 255}
	colHeader       = color.RGBA{0x0f, 0x17, 0x2a, 255}
	colHeaderAccent = color.RGBA{0x1e, 0x3a, 0x8a, 255}
	colHeaderLine   = color.RGBA{0x1f, 0x2a, 0x44, 255}
	colCard         = color.RGBA{0xff, 0xff, 0xff, 255}
	colBorder       = color.RGBA{0xd5, 0xdb, 0xe5, 255}
	colText         = color.RGBA{0x11, 0x18, 0x27, 255}
	colMuted        = color.RGBA{0x64, 0x74, 0x8b, 255}
	colLight        = color.RGBA{0xe5, 0xe7, 0xeb, 255}
	colWhite        = color.RGBA{0xff, 0xff, 0xff, 255}
	colAccent       = color.RGBA{0x25, 0x63, 0xeb, 255}
	colAccentHover  = color.RGBA{0x1d, 0x4e, 0xd8, 255}
	colBlue         = color.RGBA{0x93, 0xc5, 0xfd, 255}
	colGreen        = color.RGBA{0x34, 0xd3, 0x99, 255}
	colAmber        = color.RGBA{0xfc, 0xd3, 0x4d, 255}
	colRed          = color.RGBA{0xf8, 0x71, 0x71, 255}
	colLogBg        = color.RGBA{0x0b, 0x12, 0x20, 255}
	colLogBorder    = color.RGBA{0x1e, 0x29, 0x3b, 255}
	colLogTxt       = color.RGBA{0xd1, 0xd5, 0xdb, 255}
	colToast        = color.RGBA{0xbf, 0xdb, 0xfe, 255}
	colCheckBorder  = color.RGBA{0x94, 0xa3, 0xb8, 255}
)

type uiRenderer struct {
	regular font.Face
	small   font.Face
	title   font.Face
	mono    font.Face
}

func newUIRenderer() (*uiRenderer, error) {
	mk := func(ttf []byte, size float64) (font.Face, error) {
		f, err := opentype.Parse(ttf)
		if err != nil {
			return nil, err
		}
		return opentype.NewFace(f, &opentype.FaceOptions{Size: size, DPI: 96, Hinting: font.HintingFull})
	}
	r := &uiRenderer{}
	var err error
	if r.regular, err = mk(goregular.TTF, 13); err != nil {
		return nil, err
	}
	if r.small, err = mk(goregular.TTF, 11); err != nil {
		return nil, err
	}
	if r.title, err = mk(gobold.TTF, 18); err != nil {
		return nil, err
	}
	if r.mono, err = mk(gomono.TTF, 11); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *uiRenderer) close() {
	for _, f := range []font.Face{r.regular, r.small, r.title, r.mono} {
		if f != nil {
			_ = f.Close()
		}
	}
}

func fillRect(img *image.RGBA, x, y, w, h int, c color.Color) {
	if w <= 0 || h <= 0 {
		return
	}
	stddraw.Draw(img, image.Rect(x, y, x+w, y+h), image.NewUniform(c), image.Point{}, stddraw.Src)
}

func fillRoundRect(img *image.RGBA, x, y, w, h, rad int, c color.Color) {
	if w <= 0 || h <= 0 {
		return
	}
	if rad > w/2 {
		rad = w / 2
	}
	if rad > h/2 {
		rad = h / 2
	}
	if rad <= 0 {
		fillRect(img, x, y, w, h, c)
		return
	}
	// Middle bands and flat edge strips.
	fillRect(img, x, y+rad, w, h-2*rad, c)
	fillRect(img, x+rad, y, w-2*rad, rad, c)
	fillRect(img, x+rad, y+h-rad, w-2*rad, rad, c)
	// Quarter-circle corners.
	for dy := 0; dy < rad; dy++ {
		off := rad - int(math.Sqrt(float64(rad*rad-(rad-dy-1)*(rad-dy-1))))
		if off < 0 {
			off = 0
		}
		if off >= rad {
			continue
		}
		span := rad - off
		fillRect(img, x+off, y+dy, span, 1, c)
		fillRect(img, x+w-rad, y+dy, span, 1, c)
		fillRect(img, x+off, y+h-1-dy, span, 1, c)
		fillRect(img, x+w-rad, y+h-1-dy, span, 1, c)
	}
}

func strokeRoundRect(img *image.RGBA, x, y, w, h, rad int, border, bg color.Color) {
	fillRoundRect(img, x, y, w, h, rad, border)
	fillRoundRect(img, x+1, y+1, w-2, h-2, rad-1, bg)
}

func fillCircle(img *image.RGBA, cx, cy, rad int, c color.Color) {
	for dy := -rad; dy <= rad; dy++ {
		dx := int(math.Sqrt(float64(rad*rad - dy*dy)))
		fillRect(img, cx-dx, cy+dy, 2*dx+1, 1, c)
	}
}

func drawLine(img *image.RGBA, x0, y0, x1, y1, thick int, c color.Color) {
	dx, dy := x1-x0, y1-y0
	if dx < 0 {
		dx = -dx
	}
	if dy < 0 {
		dy = -dy
	}
	sx, sy := 1, 1
	if x0 >= x1 {
		sx = -1
	}
	if y0 >= y1 {
		sy = -1
	}
	err := dx - dy
	for {
		fillRect(img, x0-thick/2, y0-thick/2, thick, thick, c)
		if x0 == x1 && y0 == y1 {
			break
		}
		e2 := 2 * err
		if e2 > -dy {
			err -= dy
			x0 += sx
		}
		if e2 < dx {
			err += dx
			y0 += sy
		}
	}
}

func (r *uiRenderer) textWidth(face font.Face, s string) int {
	return int((font.MeasureString(face, s) + 63) >> 6)
}

func (r *uiRenderer) drawText(img *image.RGBA, face font.Face, x, baseline int, c color.Color, s string) {
	d := font.Drawer{
		Dst:  img,
		Src:  image.NewUniform(c),
		Face: face,
		Dot:  fixed.Point26_6{X: fixed.I(x), Y: fixed.I(baseline)},
	}
	d.DrawString(s)
}

func (r *uiRenderer) fit(face font.Face, s string, maxWidth int) string {
	if maxWidth <= 0 {
		return ""
	}
	if r.textWidth(face, s) <= maxWidth {
		return s
	}
	rs := []rune(s)
	for len(rs) > 0 {
		cand := string(rs) + "…"
		if r.textWidth(face, cand) <= maxWidth {
			return cand
		}
		rs = rs[:len(rs)-1]
	}
	return ""
}

func (r *uiRenderer) buttonWidth(label string, minWidth int) int {
	w := r.textWidth(r.regular, label) + 28
	if w < minWidth {
		w = minWidth
	}
	return w
}

func (r *uiRenderer) drawField(img *image.RGBA, x, y, w, h int, value string) {
	strokeRoundRect(img, x, y, w, h, 6, colBorder, colCard)
	r.drawText(img, r.regular, x+10, y+(h+10)/2, colText, r.fit(r.regular, value, w-20))
}

func (r *uiRenderer) drawButton(img *image.RGBA, x, y, w, h int, label string, primary bool) {
	bg := colCard
	fg := colText
	if primary {
		bg = colAccent
		fg = colWhite
		fillRoundRect(img, x, y, w, h, 6, bg)
	} else {
		strokeRoundRect(img, x, y, w, h, 6, colBorder, bg)
	}
	fitted := r.fit(r.regular, label, w-12)
	tw := r.textWidth(r.regular, fitted)
	tx := x + (w-tw)/2
	if tx < x+4 {
		tx = x + 4
	}
	r.drawText(img, r.regular, tx, y+(h+10)/2, fg, fitted)
}

func (r *uiRenderer) linkLabel(state, detail string) (string, color.Color) {
	switch state {
	case "up":
		return "Direct link: " + state + statusDash(detail), colGreen
	case "searching", "group-owner", "client":
		return "Direct link: " + state + statusDash(detail), colBlue
	case "unsupported":
		return "Direct link: " + state + statusDash(detail), colAmber
	case "off":
		return "Direct link: off", colLight
	case "":
		return "Direct link: —", colLight
	default:
		return "Direct link: " + state + statusDash(detail), colLight
	}
}

func statusDash(detail string) string {
	if strings.TrimSpace(detail) == "" {
		return ""
	}
	return " — " + detail
}

type uiLayout struct {
	width  int
	height int
	minH   int

	dashLabelBase int
	dashField     zone
	dashOpen      zone
	dashCopy      zone

	syncLabelBase int
	syncField     zone
	syncOpen      zone

	configLabelBase int
	configField     zone
	configOpen      zone

	debugLabelBase int
	debugBox       zone
	debugZone      zone

	logsBtn     zone
	logPathBase int
	logPathX    int
	logPathW    int

	shareBtn      zone
	shareHintBase int
	shareHintX    int
	shareHintW    int

	logBox zone
}

// layout computes every control rectangle from the current window width.
// Narrow windows stack buttons/hints instead of clipping the right edge;
// heights are content-driven so there is no empty area under the controls.
func (r *uiRenderer) layout(st uiRenderState, width int, availH int) uiLayout {
	if width < winMinW {
		width = winMinW
	}
	p := uiLayout{width: width}
	pad := winPad
	cw := width - 2*pad
	if cw < 80 {
		cw = 80
	}
	const rowGap = 10
	const btnGap = 8

	// Header.
	y := winHeaderH + 12

	// Dashboard row: field + Open + Copy. When the window is narrow the
	// buttons move beneath the field instead of being clipped.
	p.dashLabelBase = y + 11
	fieldY := y + 16
	openW := r.buttonWidth("Open", 70)
	copyW := r.buttonWidth("Copy", 70)
	const fieldMin = 150
	if cw >= fieldMin+btnGap+openW+btnGap+copyW {
		fieldW := cw - openW - copyW - 2*btnGap
		p.dashField = zone{pad, fieldY, fieldW, winFieldH, ""}
		p.dashOpen = zone{pad + fieldW + btnGap, fieldY, openW, winBtnH, actOpenDashboard}
		p.dashCopy = zone{p.dashOpen.x + openW + btnGap, fieldY, copyW, winBtnH, actCopyDashboard}
		y = fieldY + winFieldH + rowGap
	} else {
		p.dashField = zone{pad, fieldY, cw, winFieldH, ""}
		btnY := fieldY + winFieldH + btnGap
		btnW := (cw - btnGap) / 2
		p.dashOpen = zone{pad, btnY, btnW, winBtnH, actOpenDashboard}
		p.dashCopy = zone{pad + btnW + btnGap, btnY, cw - btnW - btnGap, winBtnH, actCopyDashboard}
		y = btnY + winBtnH + rowGap
	}

	// Sync folder row.
	p.syncLabelBase = y + 11
	fieldY = y + 16
	syncOpenW := r.buttonWidth("Open", 74)
	if cw >= fieldMin+btnGap+syncOpenW {
		fieldW := cw - syncOpenW - btnGap
		p.syncField = zone{pad, fieldY, fieldW, winFieldH, ""}
		p.syncOpen = zone{pad + fieldW + btnGap, fieldY, syncOpenW, winBtnH, actOpenSync}
		y = fieldY + winFieldH + rowGap
	} else {
		p.syncField = zone{pad, fieldY, cw, winFieldH, ""}
		btnY := fieldY + winFieldH + btnGap
		p.syncOpen = zone{pad, btnY, cw, winBtnH, actOpenSync}
		y = btnY + winBtnH + rowGap
	}

	// Config file row.
	p.configLabelBase = y + 11
	fieldY = y + 16
	configOpenW := r.buttonWidth("Open", 74)
	if cw >= fieldMin+btnGap+configOpenW {
		fieldW := cw - configOpenW - btnGap
		p.configField = zone{pad, fieldY, fieldW, winFieldH, ""}
		p.configOpen = zone{pad + fieldW + btnGap, fieldY, configOpenW, winBtnH, actOpenConfig}
		y = fieldY + winFieldH + rowGap
	} else {
		p.configField = zone{pad, fieldY, cw, winFieldH, ""}
		btnY := fieldY + winFieldH + btnGap
		p.configOpen = zone{pad, btnY, cw, winBtnH, actOpenConfig}
		y = btnY + winBtnH + rowGap
	}

	// Debug checkbox row.
	p.debugLabelBase = y + 15
	p.debugBox = zone{pad, y + 1, 20, 20, ""}
	hitW := cw
	if hitW > 320 {
		hitW = 320
	}
	p.debugZone = zone{pad, y, hitW, 24, actToggleDebug}
	y += 26 + 8

	// Logs toggle row.
	logLabel := "Show logs"
	if st.logsOpen {
		logLabel = "Hide logs"
	}
	logsW := r.buttonWidth(logLabel, 108)
	p.logsBtn = zone{pad, y, logsW, winBtnH, actToggleLogs}
	p.logPathBase = y + (winBtnH+10)/2
	p.logPathX = pad + logsW + 12
	p.logPathW = width - pad - p.logPathX
	y += winBtnH + 8

	// Share executable row (same action as the Windows control window).
	shareLabel := "SHARE EXE WITH KEY"
	shareW := r.buttonWidth(shareLabel, 176)
	p.shareBtn = zone{pad, y, shareW, winBtnH, actShareExe}
	hint := "save a copy with this device's group key in its name"
	hintW := r.textWidth(r.small, hint)
	if cw >= shareW+14+hintW {
		p.shareHintX = pad + shareW + 14
		p.shareHintBase = y + (winBtnH+10)/2
		p.shareHintW = width - pad - p.shareHintX
		y += winBtnH
	} else {
		p.shareHintX = pad + 2
		p.shareHintBase = y + winBtnH + 16
		p.shareHintW = cw - 2
		y += winBtnH + 20
	}

	contentEnd := y
	if st.logsOpen {
		logTop := contentEnd + 12
		boxW := width - 2*pad
		p.logBox = zone{pad, logTop, boxW, winLogsMin, ""}
		p.minH = logTop + winLogsMin + 14
		if availH > 0 {
			p.height = availH
		} else {
			p.height = logTop + winLogsDef + 14
		}
		if p.height < p.minH {
			p.height = p.minH
		}
		p.logBox.h = p.height - logTop - 14
	} else {
		p.minH = contentEnd + 14
		p.height = p.minH
		// Always paint the full client area while the user is resizing;
		// an image shorter than the window leaves uninitialized garbage
		// below the controls. The height is fitted back to minH once
		// resizing settles.
		if availH > p.height {
			p.height = availH
		}
	}
	if p.height > 4000 {
		p.height = 4000
	}
	return p
}

// draw renders the complete control window into a fresh RGBA image, returns
// the action hit zones, and reports the minimum window height for the layout.
func (r *uiRenderer) draw(st uiRenderState, width, availH int) (*image.RGBA, []zone, int) {
	p := r.layout(st, width, availH)
	img := image.NewRGBA(image.Rect(0, 0, p.width, p.height))
	fillRect(img, 0, 0, p.width, p.height, colBg)

	// Header band: app name, Direct-link state, toast.
	fillRect(img, 0, 0, p.width, winHeaderH, colHeader)
	fillRect(img, 0, winHeaderH-3, p.width, 3, colHeaderLine)
	r.drawText(img, r.title, winPad, 29, colWhite, "ChunkDrop")

	state, detail := st.linkState, st.linkDetail
	if st.opts.LinkStatus != nil {
		state, detail = st.opts.LinkStatus()
	}
	linkText, linkCol := r.linkLabel(strings.TrimSpace(state), strings.TrimSpace(detail))
	// Keep the Direct-link line readable while leaving room for a toast.
	const dotR = 3
	textX := winPad + 12
	maxLink := p.width - textX - winPad
	if st.statusMsg != "" && st.statusMsg != linkText {
		maxMsg := 260
		if maxMsg > (p.width-2*winPad)/2 {
			maxMsg = (p.width - 2*winPad) / 2
		}
		msg := r.fit(r.small, st.statusMsg, maxMsg)
		mw := r.textWidth(r.small, msg)
		r.drawText(img, r.small, p.width-winPad-mw, 53, colToast, msg)
		maxLink = p.width - textX - winPad - mw - 16
		if maxLink < 90 {
			maxLink = p.width - textX - winPad
		}
	}
	fillCircle(img, winPad+dotR, 49, dotR, linkCol)
	r.drawText(img, r.small, textX, 53, linkCol, r.fit(r.small, linkText, maxLink))

	var zones []zone

	// Dashboard row.
	r.drawText(img, r.small, winPad, p.dashLabelBase, colMuted, "DASHBOARD")
	r.drawField(img, p.dashField.x, p.dashField.y, p.dashField.w, p.dashField.h, st.opts.DashboardURL)
	r.drawButton(img, p.dashOpen.x, p.dashOpen.y, p.dashOpen.w, p.dashOpen.h, "Open", true)
	r.drawButton(img, p.dashCopy.x, p.dashCopy.y, p.dashCopy.w, p.dashCopy.h, "Copy", false)
	zones = append(zones, p.dashOpen, p.dashCopy)

	// Sync folder row.
	r.drawText(img, r.small, winPad, p.syncLabelBase, colMuted, "SYNC FOLDER")
	syncDir := st.opts.SyncDir
	if syncDir == "" {
		syncDir = "unavailable"
	}
	r.drawField(img, p.syncField.x, p.syncField.y, p.syncField.w, p.syncField.h, syncDir)
	r.drawButton(img, p.syncOpen.x, p.syncOpen.y, p.syncOpen.w, p.syncOpen.h, "Open", false)
	zones = append(zones, p.syncOpen)

	// Config path row.
	r.drawText(img, r.small, winPad, p.configLabelBase, colMuted, "CONFIG FILE")
	r.drawField(img, p.configField.x, p.configField.y, p.configField.w, p.configField.h, st.opts.ConfigPath)
	r.drawButton(img, p.configOpen.x, p.configOpen.y, p.configOpen.w, p.configOpen.h, "Open", false)
	zones = append(zones, p.configOpen)

	// Debug checkbox row.
	strokeRoundRect(img, p.debugBox.x, p.debugBox.y, p.debugBox.w, p.debugBox.h, 4, colCheckBorder, colCard)
	if st.debugOn {
		fillRoundRect(img, p.debugBox.x+2, p.debugBox.y+2, p.debugBox.w-4, p.debugBox.h-4, 3, colAccent)
		drawLine(img, p.debugBox.x+5, p.debugBox.y+10, p.debugBox.x+9, p.debugBox.y+14, 2, colWhite)
		drawLine(img, p.debugBox.x+9, p.debugBox.y+14, p.debugBox.x+15, p.debugBox.y+6, 2, colWhite)
	}
	textStart := p.debugBox.x + p.debugBox.w + 10
	debugLabel := r.fit(r.regular, "Debug mode", p.width-winPad-textStart)
	r.drawText(img, r.regular, textStart, p.debugLabelBase, colText, debugLabel)
	zones = append(zones, p.debugZone)

	// Logs toggle row.
	logLabel := "Show logs"
	if st.logsOpen {
		logLabel = "Hide logs"
	}
	r.drawButton(img, p.logsBtn.x, p.logsBtn.y, p.logsBtn.w, p.logsBtn.h, logLabel, false)
	zones = append(zones, p.logsBtn)
	if st.opts.LogFile != "" && p.logPathW > 40 {
		r.drawText(img, r.small, p.logPathX, p.logPathBase, colMuted,
			r.fit(r.small, "log file: "+st.opts.LogFile, p.logPathW))
	}

	// Share executable row.
	r.drawButton(img, p.shareBtn.x, p.shareBtn.y, p.shareBtn.w, p.shareBtn.h, "SHARE EXE WITH KEY", false)
	r.drawText(img, r.small, p.shareHintX, p.shareHintBase, colMuted,
		r.fit(r.small, "save a copy with this device's group key in its name", p.shareHintW))
	zones = append(zones, p.shareBtn)

	// Collapsible log sub-window.
	if st.logsOpen {
		bx, by, bw, bh := p.logBox.x, p.logBox.y, p.logBox.w, p.logBox.h
		strokeRoundRect(img, bx, by, bw, bh, 8, colLogBorder, colLogBg)
		lines := st.logs
		const lineH = 15
		maxLines := (bh - 16) / lineH
		if maxLines < 1 {
			maxLines = 1
		}
		if len(lines) > maxLines {
			lines = lines[len(lines)-maxLines:]
		}
		y := by + 17
		for _, ln := range lines {
			r.drawText(img, r.mono, bx+10, y, colLogTxt, r.fit(r.mono, strings.ReplaceAll(ln, "\t", "    "), bw-20))
			y += lineH
		}
		if len(lines) == 0 {
			r.drawText(img, r.mono, bx+10, by+18, colMuted, "(no log lines yet)")
		}
	}
	return img, zones, p.minH
}
