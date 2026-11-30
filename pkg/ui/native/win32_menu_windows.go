//go:build windows

package native

import (
	"fmt"
	"image"
	"unsafe"
)

// HWNDMenuOwner shows native popup menus for a window created outside of
// native.Open. Use it on the HWND's thread and close it when that attachment
// is destroyed, including when its parent is destroyed first.
type HWNDMenuOwner struct {
	hwnd     uintptr
	tracking bool
}

// NewHWNDMenuOwner binds a menu owner to an existing HWND without taking
// ownership of the window.
func NewHWNDMenuOwner(hwnd uintptr) *HWNDMenuOwner {
	return &HWNDMenuOwner{hwnd: hwnd}
}

func (m *HWNDMenuOwner) alive() bool {
	if m.hwnd == 0 {
		return false
	}
	r, _, _ := procIsWindow.Call(m.hwnd)
	return r != 0
}

// PopupMenu uses the same tracking and command handling as Window.PopupMenu.
// The point is relative to the HWND and dismissal returns -1.
func (m *HWNDMenuOwner) PopupMenu(items []MenuItem, at image.Point) (int, error) {
	return m.popupMenu(items, at, false)
}

// PopupMenuAtPointer opens the menu at the current screen pointer position.
func (m *HWNDMenuOwner) PopupMenuAtPointer(items []MenuItem) (int, error) {
	return m.popupMenu(items, image.Point{}, true)
}

func (m *HWNDMenuOwner) popupMenu(items []MenuItem, at image.Point, atPointer bool) (int, error) {
	if m.hwnd == 0 {
		return -1, ErrClosed
	}
	if !m.alive() {
		return -1, ErrParentGone
	}
	if m.tracking {
		return -1, nil
	}
	ids := win32MenuCommands(items)
	cmd := uintptr(0)
	var build func([]MenuItem) (uintptr, error)
	build = func(items []MenuItem) (uintptr, error) {
		menu, _, err := procCreatePopupMenu.Call()
		if menu == 0 {
			return 0, fmt.Errorf("native: CreatePopupMenu: %w", err)
		}
		complete := false
		defer func() {
			if !complete {
				procDestroyMenu.Call(menu)
			}
		}()
		for _, it := range items {
			label := utf16Ptr(it.Label)
			var flags uintptr = mfString
			if it.Disabled {
				flags |= mfGrayed
			}
			if it.Checked {
				flags |= mfChecked
			}
			var id uintptr
			switch {
			case it.Separator:
				flags, label = mfSeparator, nil
			case len(it.Items) > 0:
				sub, err := build(it.Items)
				if err != nil {
					return 0, err
				}
				flags |= mfPopup
				id = sub
			default:
				cmd++
				id = cmd
			}
			if r, _, err := procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(label))); r == 0 {
				if flags&mfPopup != 0 {
					procDestroyMenu.Call(id)
				}
				return 0, fmt.Errorf("native: AppendMenuW: %w", err)
			}
			if it.Radio && it.Checked && flags&(mfPopup|mfSeparator) == 0 {
				procCheckMenuRadioItem.Call(menu, id, id, id, 0) // MF_BYCOMMAND
			}
		}
		complete = true
		return menu, nil
	}
	menu, err := build(items)
	if err != nil {
		return -1, err
	}
	defer procDestroyMenu.Call(menu) // destroys the submenus too
	pt := win32Pt{int32(at.X), int32(at.Y)}
	if atPointer {
		if r, _, err := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt))); r == 0 {
			return -1, fmt.Errorf("native: GetCursorPos: %w", err)
		}
	} else if r, _, _ := procClientToScreen.Call(m.hwnd, uintptr(unsafe.Pointer(&pt))); r == 0 {
		return -1, ErrParentGone
	}
	m.tracking = true
	r, _, _ := procTrackPopupMenuEx.Call(menu, tpmReturnCmd|tpmRightButton|tpmNoNotify,
		uintptr(pt.X), uintptr(pt.Y), m.hwnd, 0)
	m.tracking = false
	if !m.alive() {
		return -1, ErrClosed
	}
	if r == 0 || int(r) >= len(ids) {
		return -1, nil
	}
	return ids[r], nil
}

func (m *HWNDMenuOwner) cancel() {
	if m.tracking {
		procEndMenu.Call()
	}
}

// Close cancels any running menu and invalidates this binding. The HWND
// remains owned by its caller.
func (m *HWNDMenuOwner) Close() {
	if m.hwnd != 0 {
		m.hwnd = 0
		m.cancel()
	}
}
