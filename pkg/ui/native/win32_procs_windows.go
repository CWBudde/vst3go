//go:build windows

package native

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// x/sys/windows covers few GUI calls, so the backend loads its own.
var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")
	comdlg32 = windows.NewLazySystemDLL("comdlg32.dll")

	procRegisterClassExW           = user32.NewProc("RegisterClassExW")
	procCreateWindowExW            = user32.NewProc("CreateWindowExW")
	procDestroyWindow              = user32.NewProc("DestroyWindow")
	procDefWindowProcW             = user32.NewProc("DefWindowProcW")
	procIsWindow                   = user32.NewProc("IsWindow")
	procShowWindow                 = user32.NewProc("ShowWindow")
	procUpdateWindow               = user32.NewProc("UpdateWindow")
	procInvalidateRect             = user32.NewProc("InvalidateRect")
	procBeginPaint                 = user32.NewProc("BeginPaint")
	procEndPaint                   = user32.NewProc("EndPaint")
	procFillRect                   = user32.NewProc("FillRect")
	procGetClientRect              = user32.NewProc("GetClientRect")
	procSetWindowPos               = user32.NewProc("SetWindowPos")
	procSetWindowLongPtrW          = user32.NewProc(longPtrName("SetWindowLong"))
	procGetWindowLongPtrW          = user32.NewProc(longPtrName("GetWindowLong"))
	procSetCapture                 = user32.NewProc("SetCapture")
	procReleaseCapture             = user32.NewProc("ReleaseCapture")
	procGetCapture                 = user32.NewProc("GetCapture")
	procSetFocus                   = user32.NewProc("SetFocus")
	procGetKeyState                = user32.NewProc("GetKeyState")
	procLoadCursorW                = user32.NewProc("LoadCursorW")
	procSetCursor                  = user32.NewProc("SetCursor")
	procGetCursorPos               = user32.NewProc("GetCursorPos")
	procScreenToClient             = user32.NewProc("ScreenToClient")
	procClientToScreen             = user32.NewProc("ClientToScreen")
	procTrackMouseEvent            = user32.NewProc("TrackMouseEvent")
	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procPostMessageW               = user32.NewProc("PostMessageW")
	procGetAncestor                = user32.NewProc("GetAncestor")
	procMonitorFromRect            = user32.NewProc("MonitorFromRect")
	procGetMonitorInfoW            = user32.NewProc("GetMonitorInfoW")
	procCreatePopupMenu            = user32.NewProc("CreatePopupMenu")
	procAppendMenuW                = user32.NewProc("AppendMenuW")
	procCheckMenuRadioItem         = user32.NewProc("CheckMenuRadioItem")
	procTrackPopupMenuEx           = user32.NewProc("TrackPopupMenuEx")
	procEndMenu                    = user32.NewProc("EndMenu")
	procDestroyMenu                = user32.NewProc("DestroyMenu")
	procMessageBoxW                = user32.NewProc("MessageBoxW")

	procSetDIBitsToDevice = gdi32.NewProc("SetDIBitsToDevice")
	procStretchDIBits     = gdi32.NewProc("StretchDIBits")
	procSetStretchBltMode = gdi32.NewProc("SetStretchBltMode")
	procGetStockObject    = gdi32.NewProc("GetStockObject")

	procGetModuleHandleExW = kernel32.NewProc("GetModuleHandleExW")
	procGlobalAlloc        = kernel32.NewProc("GlobalAlloc")
	procGlobalFree         = kernel32.NewProc("GlobalFree")
	procGlobalLock         = kernel32.NewProc("GlobalLock")
	procGlobalUnlock       = kernel32.NewProc("GlobalUnlock")
	procGlobalSize         = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory      = kernel32.NewProc("RtlMoveMemory")

	procGetOpenFileNameW     = comdlg32.NewProc("GetOpenFileNameW")
	procCommDlgExtendedError = comdlg32.NewProc("CommDlgExtendedError")
)

// longPtrName picks SetWindowLongPtrW or GetWindowLongPtrW, which 32-bit
// user32 only has as macros for the plain Long versions.
func longPtrName(base string) string {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return base + "W"
	}
	return base + "PtrW"
}

const (
	wsChild        = 0x40000000
	wsPopup        = 0x80000000
	wsClipSiblings = 0x04000000
	wsClipChildren = 0x02000000

	wsExTopmost    = 0x00000008
	wsExToolWindow = 0x00000080
	wsExNoActivate = 0x08000000

	csDblClks = 0x0008

	swShowNA         = 8
	swShowNoActivate = 4

	swpNoMove     = 0x0002
	swpNoZOrder   = 0x0004
	swpNoActivate = 0x0010

	gaRoot = 2

	tmeLeave = 0x00000002

	cfUnicodeText = 13
	gmemMoveable  = 0x0002

	monitorDefaultToNearest = 2

	mfString    = 0x0000
	mfGrayed    = 0x0001
	mfChecked   = 0x0008
	mfPopup     = 0x0010
	mfSeparator = 0x0800

	tpmRightButton = 0x0002
	tpmNoNotify    = 0x0080
	tpmReturnCmd   = 0x0100

	mbOK              = 0x00000000
	mbIconInformation = 0x00000040

	ofnNoChangeDir   = 0x00000008
	ofnExplorer      = 0x00080000
	ofnPathMustExist = 0x00000800
	ofnFileMustExist = 0x00001000

	dibRGBColors = 0
	biRGB        = 0
	srcCopy      = 0x00cc0020
	colorOnColor = 3
	blackBrush   = 4

	getModuleHandleExFlagUnchangedRefcount = 0x00000002
	getModuleHandleExFlagFromAddress       = 0x00000004

	idcArrow    = 32512
	idcIBeam    = 32513
	idcCross    = 32515
	idcSizeWE   = 32644
	idcSizeNS   = 32645
	idcHand     = 32649
	defaultIDC  = idcArrow
	maxFilePath = 32768
)

// gwlpUserData is GWLP_USERDATA, -21, as a call argument.
const gwlpUserData = ^uintptr(20)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type win32Rect struct{ Left, Top, Right, Bottom int32 }

type win32Pt struct{ X, Y int32 }

type paintStruct struct {
	HDC       uintptr
	Erase     int32
	Paint     win32Rect
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type trackMouseEvent struct {
	Size      uint32
	Flags     uint32
	Track     uintptr
	HoverTime uint32
}

type monitorInfo struct {
	Size    uint32
	Monitor win32Rect
	Work    win32Rect
	Flags   uint32
}

type openFileName struct {
	StructSize    uint32
	Owner         uintptr
	Instance      uintptr
	Filter        *uint16
	CustomFilter  *uint16
	MaxCustFilter uint32
	FilterIndex   uint32
	File          *uint16
	MaxFile       uint32
	FileTitle     *uint16
	MaxFileTitle  uint32
	InitialDir    *uint16
	Title         *uint16
	Flags         uint32
	FileOffset    uint16
	FileExtension uint16
	DefExt        *uint16
	CustData      uintptr
	Hook          uintptr
	TemplateName  *uint16
	Reserved      uintptr
	Reserved2     uint32
	FlagsEx       uint32
}

// utf16Ptr converts s for a call, dropping anything after a NUL.
func utf16Ptr(s string) *uint16 {
	for i := range len(s) {
		if s[i] == 0 {
			s = s[:i]
			break
		}
	}
	p, _ := windows.UTF16PtrFromString(s)
	return p
}
