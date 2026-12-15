//go:build linux

package gui

import (
	"image"
	"image/color"
	stddraw "image/draw"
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
	winWidth      = 660
	winCollapsedH = 342
	winExpandedH  = 596
)

type action string

const (
	actOpenDashboard action = "open-dashboard"
	actCopyDashboard action = "copy-dashboard"
	actOpenSync      action = "open-sync"
	actOpenConfig    action = "open-config"
	actToggleDebug   action = "toggle-debug"
	actToggleLogs    action = "toggle-logs"
)

type zone struct {
	x, y, w, h int
	act        action
}

type uiRenderState struct {
	opts      *Options
	logsOpen  bool
	logs      []string
	debugOn   bool
	statusMsg string
	now       time.Time
}

var (
	colBg     = color.RGBA{0xf5, 0xf7, 0xfa, 255}
	colHeader = color.RGBA{0x11, 0x18, 0x27, 255}
	colCard   = color.RGBA{0xff, 0xff, 0xff, 255}
	colBorder = color.RGBA{0xd1, 0xd5, 0xdb, 255}
	colText   = color.RGBA{0x11, 0x18, 0x27, 255}
	colMuted  = color.RGBA{0x6b, 0x72, 0x80, 255}
	colLight  = color.RGBA{0xe5, 0xe7, 0xeb, 255}
	colWhite  = color.RGBA{0xff, 0xff, 0xff, 255}
	colAccent = color.RGBA{0x25, 0x63, 0xeb, 255}
	colBlue   = color.RGBA{0x93, 0xc5, 0xfd, 255}
	colGreen  = color.RGBA{0x6e, 0xe7, 0xb7, 255}
	colAmber  = color.RGBA{0xfc, 0xd3, 0x4d, 255}
	colRed    = color.RGBA{0xf8, 0x71, 0x71, 255}
	colLogBg  = color.RGBA{0x0b, 0x12, 0x20, 255}
	colLogTxt = color.RGBA{0xd1, 0xd5, 0xdb, 255}
	colToast  = color.RGBA{0xbf, 0xdb, 0xfe, 255}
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

func (r *uiRenderer) drawField(img *image.RGBA, x, y, w int, value string) {
	fillRect(img, x, y, w, 28, colCard)
	fillRect(img, x, y, w, 1, colBorder)
	fillRect(img, x, y+27, w, 1, colBorder)
	fillRect(img, x, y, 1, 28, colBorder)
	fillRect(img, x+w-1, y, 1, 28, colBorder)
	r.drawText(img, r.regular, x+9, y+19, colText, r.fit(r.regular, value, w-18))
}

func (r *uiRenderer) drawButton(img *image.RGBA, x, y, w, h int, label string, primary bool) {
	bg := colCard
	fg := colText
	if primary {
		bg = colAccent
		fg = colWhite
	}
	fillRect(img, x, y, w, h, bg)
	if !primary {
		fillRect(img, x, y, w, 1, colBorder)
		fillRect(img, x, y+h-1, w, 1, colBorder)
		fillRect(img, x, y, 1, h, colBorder)
		fillRect(img, x+w-1, y, 1, h, colBorder)
	}
	tw := r.textWidth(r.regular, label)
	tx := x + (w-tw)/2
	if tx < x+4 {
		tx = x + 4
	}
	r.drawText(img, r.regular, tx, y+(h+13)/2-1, fg, label)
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

// draw renders the complete control window into a fresh RGBA image and
// returns the action hit zones for click handling.
func (r *uiRenderer) draw(st uiRenderState) (*image.RGBA, []zone) {
	h := winCollapsedH
	if st.logsOpen {
		h = winExpandedH
	}
	img := image.NewRGBA(image.Rect(0, 0, winWidth, h))
	fillRect(img, 0, 0, winWidth, h, colBg)

	// Header band: app name, version, Direct-link state, toast.
	fillRect(img, 0, 0, winWidth, 66, colHeader)
	r.drawText(img, r.title, 18, 30, colWhite, "ChunkDrop Engine")
	version := strings.TrimSpace(st.opts.Version)
	if version == "" {
		version = "M1"
	}
	vw := r.textWidth(r.small, version)
	r.drawText(img, r.small, winWidth-18-vw, 29, colBlue, version)

	state, detail := "", ""
	if st.opts.LinkStatus != nil {
		state, detail = st.opts.LinkStatus()
	}
	linkText, linkCol := r.linkLabel(strings.TrimSpace(state), strings.TrimSpace(detail))
	// Keep the Direct-link line readable while leaving room for a toast.
	maxLink := 400
	if st.statusMsg != "" && st.statusMsg != linkText {
		maxLink = 390
	}
	r.drawText(img, r.small, 18, 53, linkCol, r.fit(r.small, linkText, maxLink))
	if st.statusMsg != "" {
		msg := r.fit(r.small, st.statusMsg, 260)
		mw := r.textWidth(r.small, msg)
		r.drawText(img, r.small, winWidth-18-mw, 53, colToast, msg)
	}

	var zones []zone

	// Dashboard row.
	r.drawText(img, r.small, 18, 88, colMuted, "DASHBOARD")
	r.drawField(img, 18, 98, 436, st.opts.DashboardURL)
	r.drawButton(img, 462, 98, 78, 28, "Open", true)
	r.drawButton(img, 548, 98, 94, 28, "Copy", false)
	zones = append(zones,
		zone{462, 98, 78, 28, actOpenDashboard},
		zone{548, 98, 94, 28, actCopyDashboard},
	)

	// Sync folder row.
	r.drawText(img, r.small, 18, 148, colMuted, "SYNC FOLDER")
	syncDir := st.opts.SyncDir
	if syncDir == "" {
		syncDir = "unavailable"
	}
	r.drawField(img, 18, 158, 514, syncDir)
	r.drawButton(img, 540, 158, 102, 28, "Open", false)
	zones = append(zones, zone{540, 158, 102, 28, actOpenSync})

	// Config path row.
	r.drawText(img, r.small, 18, 208, colMuted, "CONFIG FILE")
	r.drawField(img, 18, 218, 514, st.opts.ConfigPath)
	r.drawButton(img, 540, 218, 102, 28, "Open", false)
	zones = append(zones, zone{540, 218, 102, 28, actOpenConfig})

	// Debug checkbox row.
	cbx, cby := 18, 260
	fillRect(img, cbx, cby, 18, 18, colCard)
	fillRect(img, cbx, cby, 18, 1, colMuted)
	fillRect(img, cbx, cby+17, 18, 1, colMuted)
	fillRect(img, cbx, cby, 1, 18, colMuted)
	fillRect(img, cbx+17, cby, 1, 18, colMuted)
	if st.debugOn {
		fillRect(img, cbx+2, cby+2, 14, 14, colAccent)
		drawLine(img, cbx+4, cby+9, cbx+8, cby+13, 2, colWhite)
		drawLine(img, cbx+8, cby+13, cbx+14, cby+5, 2, colWhite)
	}
	r.drawText(img, r.regular, cbx+28, cby+14, colText, "Debug mode (verbose logs)")
	r.drawText(img, r.small, cbx+28, cby+30, colMuted, "applies immediately — no restart; saved to engine.toml")
	zones = append(zones, zone{cbx, cby, 360, 26, actToggleDebug})

	// Logs toggle row.
	logLabel := "Show logs"
	if st.logsOpen {
		logLabel = "Hide logs"
	}
	r.drawButton(img, 18, 302, 126, 28, logLabel, false)
	zones = append(zones, zone{18, 302, 126, 28, actToggleLogs})
	if st.opts.LogFile != "" {
		r.drawText(img, r.small, 156, 321, colMuted, r.fit(r.small, "log file: "+st.opts.LogFile, winWidth-18-156))
	}

	// Collapsible log sub-window.
	if st.logsOpen {
		bx, by, bw, bh := 18, 338, winWidth-36, 240
		fillRect(img, bx, by, bw, bh, colLogBg)
		lines := st.logs
		const lineH = 15
		maxLines := (bh - 16) / lineH
		if maxLines < 1 {
			maxLines = 1
		}
		if len(lines) > maxLines {
			lines = lines[len(lines)-maxLines:]
		}
		y := by + 16
		for _, ln := range lines {
			r.drawText(img, r.mono, bx+8, y, colLogTxt, r.fit(r.mono, strings.ReplaceAll(ln, "\t", "    "), bw-16))
			y += lineH
		}
		if len(lines) == 0 {
			r.drawText(img, r.mono, bx+8, by+18, colMuted, "(no log lines yet)")
		}
	}
	return img, zones
}
