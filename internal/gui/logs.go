package gui

import "chunkdrop/internal/logx"

// logLines returns a snapshot of the in-memory log ring buffer (filled
// from process start by cmd/engine; same lines the terminal shows).
func logLines() []string {
	lines := logx.Lines()
	out := make([]string, len(lines))
	copy(out, lines)
	return out
}
