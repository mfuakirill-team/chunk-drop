//go:build windows

package gui

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	mbYesNo         = 0x00000004
	mbIconQuestion  = 0x00000020
	mbSetForeground = 0x00010000
	idYes           = 6

	ofnHideReadOnly  = 0x00000004
	ofnNoChangeDir   = 0x00000008
	ofnPathMustExist = 0x00000800
	ofnExplorer      = 0x00080000
)

var (
	modComdlg32          = windows.NewLazySystemDLL("comdlg32.dll")
	procMessageBoxW      = modUser32.NewProc("MessageBoxW")
	procGetSaveFileNameW = modComdlg32.NewProc("GetSaveFileNameW")
)

type openFileNameW struct {
	StructSize      uint32
	HwndOwner       uintptr
	Instance        uintptr
	Filter          *uint16
	CustomFilter    *uint16
	MaxCustomFilter uint32
	FilterIndex     uint32
	File            *uint16
	MaxFile         uint32
	FileTitle       *uint16
	MaxFileTitle    uint32
	InitialDir      *uint16
	Title           *uint16
	Flags           uint32
	FileOffset      uint16
	FileExtension   uint16
	DefExt          *uint16
	CustData        uintptr
	FnHook          uintptr
	TemplateName    *uint16
	PvReserved      uintptr
	DwReserved      uint32
	FlagsEx         uint32
}

func messageBox(owner uintptr, text, title string, flags uint32) int32 {
	t, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return 0
	}
	c, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return 0
	}
	r, _, _ := procMessageBoxW.Call(owner,
		uintptr(unsafe.Pointer(t)),
		uintptr(unsafe.Pointer(c)),
		uintptr(flags))
	runtime.KeepAlive(t)
	runtime.KeepAlive(c)
	return int32(r)
}

// saveFileDialog opens the standard Windows Save dialog with defaultName
// prefilled and returns the selected path. ok is false when cancelled.
func saveFileDialog(owner uintptr, defaultName, title string) (path string, ok bool) {
	if defaultName == "" {
		return "", false
	}
	label, err := windows.UTF16FromString("Executable (*.exe)")
	if err != nil {
		return "", false
	}
	pattern, err := windows.UTF16FromString("*.exe")
	if err != nil {
		return "", false
	}
	filter := append(append(label, pattern...), 0)
	titleW, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return "", false
	}
	defExt, err := windows.UTF16PtrFromString("exe")
	if err != nil {
		return "", false
	}
	nameW, err := windows.UTF16FromString(defaultName)
	if err != nil {
		return "", false
	}
	buf := make([]uint16, 32768)
	copy(buf, nameW)

	ofn := openFileNameW{
		StructSize:  uint32(unsafe.Sizeof(openFileNameW{})),
		HwndOwner:   owner,
		Filter:      &filter[0],
		FilterIndex: 1,
		File:        &buf[0],
		MaxFile:     uint32(len(buf)),
		Title:       titleW,
		Flags: ofnHideReadOnly | ofnNoChangeDir | ofnPathMustExist |
			ofnExplorer,
		DefExt: defExt,
	}
	r, _, _ := procGetSaveFileNameW.Call(uintptr(unsafe.Pointer(&ofn)))
	runtime.KeepAlive(filter)
	runtime.KeepAlive(titleW)
	runtime.KeepAlive(defExt)
	runtime.KeepAlive(buf)
	runtime.KeepAlive(&ofn)
	if r == 0 {
		return "", false
	}
	return windows.UTF16ToString(buf), true
}
