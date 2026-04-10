//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"
)

const (
	bgColor         = 0x1E1E1E
	controlBgColor  = 0x252526
	buttonColor     = 0x0E639C
	buttonDown      = 0x094771
	buttonOff       = 0x3A3A3A
	progressBg      = 0x2A2A2A
	progressBar     = 0x007ACC
	borderColor     = 0x3C3C3C
	whiteColor      = 0xF0F0F0
	wmSetIcon       = 0x0080
	iconSmall       = 0
	iconBig         = 1
	swShowNormal    = 1
	WM_APP_PROGRESS = 0x8001
	WM_APP_DONE     = 0x8002
)

const (
	WM_CREATE        = 0x0001
	WM_DESTROY       = 0x0002
	WM_SIZE          = 0x0005
	WM_PAINT         = 0x000F
	WM_CLOSE         = 0x0010
	WM_COMMAND       = 0x0111
	WM_CTLCOLORBTN   = 0x0135
	WM_CTLCOLOREDIT  = 0x0133
	WM_SETFONT       = 0x0030
	WM_DRAWITEM      = 0x002B
	WM_ERASEBKGND    = 0x0014
	WM_GETMINMAXINFO = 0x0024
	WM_LBUTTONDOWN   = 0x0201
	WM_LBUTTONUP     = 0x0202
)

const (
	WS_OVERLAPPED    = 0x00000000
	WS_CHILD         = 0x40000000
	WS_CAPTION       = 0x00C00000
	WS_SYSMENU       = 0x00080000
	WS_THICKFRAME    = 0x00040000
	WS_MINIMIZEBOX   = 0x00020000
	WS_MAXIMIZEBOX   = 0x00010000
	WS_VISIBLE       = 0x10000000
	WS_EX_APPWINDOW  = 0x00040000
	WS_EX_CLIENTEDGE = 0x00000200
	ES_AUTOHSCROLL   = 0x0080
	BS_PUSHBUTTON    = 0x00000000
	BS_OWNERDRAW     = 0x0000000B
	WS_TABSTOP       = 0x00010000
	WS_BORDER        = 0x00800000
)

const (
	MB_OK              = 0x00000000
	MB_ICONERROR       = 0x00000010
	MB_ICONINFORMATION = 0x00000040
	TRANSPARENT        = 1
	DT_CENTER          = 0x00000001
	DT_VCENTER         = 0x00000004
	DT_SINGLELINE      = 0x00000020
	DT_END_ELLIPSIS    = 0x00008000
)

const (
	ctrlPathEdit  = 1001
	ctrlBrowseBtn = 1002
	EN_CHANGE     = 0x0300
	BN_CLICKED    = 0

	BIF_RETURNONLYFSDIRS = 0x00000001
	BIF_NEWDIALOGSTYLE   = 0x00000040
	BFFM_INITIALIZED     = 0x00000001
	BFFM_SETSELECTIONW   = 0x0467
	ODS_SELECTED         = 0x0001
	WM_TIMER             = 0x0113
)

const (
	uiTimerID       = 1
	uiTimerInterval = 33
)

type RECT struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type POINT struct {
	X int32
	Y int32
}

type MSG struct {
	HWnd    syscall.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

type PAINTSTRUCT struct {
	Hdc       syscall.Handle
	Erase     int32
	RcPaint   RECT
	Restore   int32
	IncUpdate int32
	Reserved  [32]byte
}

type DRAWITEMSTRUCT struct {
	CtlType    uint32
	CtlID      uint32
	ItemID     uint32
	ItemAction uint32
	ItemState  uint32
	HwndItem   syscall.Handle
	Hdc        syscall.Handle
	RcItem     RECT
	ItemData   uintptr
}

type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     syscall.Handle
	HIcon         syscall.Handle
	HCursor       syscall.Handle
	HbrBackground syscall.Handle
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       syscall.Handle
}

type WINDOWPLACEMENT struct {
	Length           uint32
	Flags            uint32
	ShowCmd          uint32
	PtMinPosition    POINT
	PtMaxPosition    POINT
	RcNormalPosition RECT
}

type MINMAXINFO struct {
	PtReserved     POINT
	PtMaxSize      POINT
	PtMaxPosition  POINT
	PtMinTrackSize POINT
	PtMaxTrackSize POINT
}

type BROWSEINFO struct {
	HwndOwner      syscall.Handle
	PidlRoot       uintptr
	PszDisplayName *uint16
	LpszTitle      *uint16
	UlFlags        uint32
	Lpfn           uintptr
	LParam         uintptr
	IImage         int32
}

type uiState struct {
	mu           sync.Mutex
	running      bool
	pressed      bool
	phase        string
	detail       string
	done         int
	total        int
	animTick     uint32
	labelRect    RECT
	buttonRect   RECT
	progressRect RECT
	inputRect    RECT
	browseRect   RECT
	font         syscall.Handle
	controlBrush syscall.Handle
	message      string
	messageErr   bool
	targetDir    string
	editHWND     syscall.Handle
	browseHWND   syscall.Handle
}

var (
	user32   = syscall.NewLazyDLL("user32.dll")
	gdi32    = syscall.NewLazyDLL("gdi32.dll")
	dwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	shell32  = syscall.NewLazyDLL("shell32.dll")

	procRegisterClassExW                        = user32.NewProc("RegisterClassExW")
	procCreateWindowExW                         = user32.NewProc("CreateWindowExW")
	procDefWindowProcW                          = user32.NewProc("DefWindowProcW")
	procGetMessageW                             = user32.NewProc("GetMessageW")
	procTranslateMessage                        = user32.NewProc("TranslateMessage")
	procDispatchMessageW                        = user32.NewProc("DispatchMessageW")
	procShowWindow                              = user32.NewProc("ShowWindow")
	procUpdateWindow                            = user32.NewProc("UpdateWindow")
	procPostQuitMessage                         = user32.NewProc("PostQuitMessage")
	procDestroyWindow                           = user32.NewProc("DestroyWindow")
	procBeginPaint                              = user32.NewProc("BeginPaint")
	procEndPaint                                = user32.NewProc("EndPaint")
	procGetClientRect                           = user32.NewProc("GetClientRect")
	procGetWindowPlacement                      = user32.NewProc("GetWindowPlacement")
	procSetWindowTextW                          = user32.NewProc("SetWindowTextW")
	procGetWindowTextW                          = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW                    = user32.NewProc("GetWindowTextLengthW")
	procInvalidateRect                          = user32.NewProc("InvalidateRect")
	procLoadCursorW                             = user32.NewProc("LoadCursorW")
	procLoadIconW                               = user32.NewProc("LoadIconW")
	procMessageBoxW                             = user32.NewProc("MessageBoxW")
	procGetSystemMetrics                        = user32.NewProc("GetSystemMetrics")
	procMoveWindow                              = user32.NewProc("MoveWindow")
	procSetFocus                                = user32.NewProc("SetFocus")
	procSetCapture                              = user32.NewProc("SetCapture")
	procReleaseCapture                          = user32.NewProc("ReleaseCapture")
	procSetTimer                                = user32.NewProc("SetTimer")
	procKillTimer                               = user32.NewProc("KillTimer")
	procEnableWindow                            = user32.NewProc("EnableWindow")
	procCreateSolidBrush                        = gdi32.NewProc("CreateSolidBrush")
	procCreatePen                               = gdi32.NewProc("CreatePen")
	procDeleteObject                            = gdi32.NewProc("DeleteObject")
	procFillRect                                = user32.NewProc("FillRect")
	procSetTextColor                            = gdi32.NewProc("SetTextColor")
	procSetBkMode                               = gdi32.NewProc("SetBkMode")
	procSelectObject                            = gdi32.NewProc("SelectObject")
	procDrawTextW                               = user32.NewProc("DrawTextW")
	procCreateFontW                             = gdi32.NewProc("CreateFontW")
	procRoundRect                               = gdi32.NewProc("RoundRect")
	procSetBkColor                              = gdi32.NewProc("SetBkColor")
	procGetModuleHandleW                        = kernel32.NewProc("GetModuleHandleW")
	procGetModuleFileNameW                      = kernel32.NewProc("GetModuleFileNameW")
	procDwmSetWindowAttribute                   = dwmapi.NewProc("DwmSetWindowAttribute")
	procSetCurrentProcessExplicitAppUserModelID = shell32.NewProc("SetCurrentProcessExplicitAppUserModelID")
	procSHBrowseForFolderW                      = shell32.NewProc("SHBrowseForFolderW")
	procSHGetPathFromIDListW                    = shell32.NewProc("SHGetPathFromIDListW")
	procCoTaskMemFree                           = syscall.NewLazyDLL("ole32.dll").NewProc("CoTaskMemFree")
	procSendMessageW                            = user32.NewProc("SendMessageW")
	procPostMessageW                            = user32.NewProc("PostMessageW")
)

var (
	hInstance syscall.Handle
	mainHWND  syscall.Handle
	ui        = &uiState{message: windowText, phase: "idle"}
)

func main() {
	runtime.LockOSThread()
	_ = setAppUserModelID(appName)
	hInstance = moduleHandle()

	if err := registerWindowClass(); err != nil {
		panic(err)
	}

	st := loadWindowState()
	if st.TargetDir == "" {
		if exeDir, err := executableDir(); err == nil {
			st.TargetDir = exeDir
		}
	}
	ui.mu.Lock()
	ui.targetDir = st.TargetDir
	ui.mu.Unlock()
	x, y, w, h := initialWindowRect(st)
	mainHWND = createMainWindow(x, y, w, h)
	if mainHWND == 0 {
		panic("创建窗口失败")
	}
	_ = enableDarkCaption(mainHWND)
	_ = applyWindowIcons(mainHWND)

	procShowWindow.Call(uintptr(mainHWND), swShowNormal)
	procUpdateWindow.Call(uintptr(mainHWND))

	var msg MSG
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func registerWindowClass() error {
	classPtr, err := syscall.UTF16PtrFromString(className)
	if err != nil {
		return err
	}
	icon := loadIcon(1)
	if icon == 0 {
		icon = loadIcon(32512)
	}
	cursor := loadCursor(32512)

	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(windowProc),
		HInstance:     hInstance,
		HIcon:         icon,
		HCursor:       cursor,
		HbrBackground: 0,
		LpszClassName: classPtr,
		HIconSm:       icon,
	}
	r, _, errCall := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	if r == 0 {
		if errCall != syscall.Errno(0) {
			return errCall
		}
		return errors.New("注册窗口类失败")
	}
	return nil
}

func createMainWindow(x, y, w, h int32) syscall.Handle {
	classPtr, _ := syscall.UTF16PtrFromString(className)
	titlePtr, _ := syscall.UTF16PtrFromString(windowText)
	r, _, _ := procCreateWindowExW.Call(
		WS_EX_APPWINDOW,
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		WS_OVERLAPPED|WS_CAPTION|WS_SYSMENU|WS_THICKFRAME|WS_MINIMIZEBOX|WS_MAXIMIZEBOX|WS_VISIBLE,
		uintptr(x), uintptr(y), uintptr(w), uintptr(h),
		0, 0, uintptr(hInstance), 0,
	)
	return syscall.Handle(r)
}

func windowProc(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_CREATE:
		ui.mu.Lock()
		ui.font = createUIFont()
		ui.controlBrush = newBrush(controlBgColor)
		ui.running = false
		ui.pressed = false
		ui.phase = "idle"
		ui.detail = ""
		ui.done = 0
		ui.total = 0
		ui.message = windowText
		ui.messageErr = false
		ui.mu.Unlock()
		createChildControls(hwnd)
		updateLayout(hwnd)
		setControlFont(ui.editHWND, ui.font)
		setControlFont(ui.browseHWND, ui.font)
		setEditText(ui.editHWND, currentTargetDir())
		_ = setWindowText(hwnd, windowText)
		return 0
	case WM_SIZE:
		updateLayout(hwnd)
		invalidate(hwnd)
		return 0
	case WM_TIMER:
		if wParam == uiTimerID {
			ui.mu.Lock()
			if ui.running {
				ui.animTick++
				ui.mu.Unlock()
				invalidateProgress(hwnd)
				return 0
			}
			ui.mu.Unlock()
		}
		return 0
	case WM_COMMAND:
		id := int32(wParam & 0xFFFF)
		code := uint16((wParam >> 16) & 0xFFFF)
		switch id {
		case ctrlBrowseBtn:
			if code == BN_CLICKED && !isRunning() {
				if dir, ok := browseForDirectoryDialog(hwnd, currentTargetDir()); ok {
					setEditText(ui.editHWND, dir)
					setCurrentTargetDir(dir)
				}
			}
		case ctrlPathEdit:
			if code == EN_CHANGE {
				setCurrentTargetDir(getEditText(ui.editHWND))
			}
		}
		return 0
	case WM_CTLCOLOREDIT, WM_CTLCOLORBTN:
		if ui.controlBrush != 0 {
			hdc := syscall.Handle(wParam)
			setTextColor(hdc, whiteColor)
			setBkColor(hdc, controlBgColor)
			setBkMode(hdc, TRANSPARENT)
			return uintptr(ui.controlBrush)
		}
		return 0
	case WM_DRAWITEM:
		dis := (*DRAWITEMSTRUCT)(unsafe.Pointer(lParam))
		if dis != nil && dis.HwndItem == ui.browseHWND {
			drawBrowseButton(dis)
			return 1
		}
		return 0
	case WM_GETMINMAXINFO:
		mmi := (*MINMAXINFO)(unsafe.Pointer(lParam))
		mmi.PtMinTrackSize = POINT{X: 420, Y: 310}
		return 0
	case WM_LBUTTONDOWN:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		if !isRunning() && pointInRect(x, y, getButtonRect()) {
			ui.mu.Lock()
			ui.pressed = true
			ui.mu.Unlock()
			procSetCapture.Call(uintptr(hwnd))
			invalidate(hwnd)
		}
		return 0
	case WM_LBUTTONUP:
		x := int32(int16(lParam & 0xFFFF))
		y := int32(int16((lParam >> 16) & 0xFFFF))
		ui.mu.Lock()
		pressed := ui.pressed
		ui.pressed = false
		ui.mu.Unlock()
		procReleaseCapture.Call()
		if pressed && !isRunning() && pointInRect(x, y, getButtonRect()) {
			startProcessing(hwnd)
		}
		invalidate(hwnd)
		return 0
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		paint(hwnd)
		return 0
	case WM_APP_PROGRESS:
		updateTitle()
		invalidateProgress(hwnd)
		return 0
	case WM_APP_DONE:
		ui.mu.Lock()
		ui.running = false
		msgText := ui.message
		msgErr := ui.messageErr
		ui.mu.Unlock()
		procKillTimer.Call(uintptr(hwnd), uiTimerID)
		updateTitle()
		invalidate(hwnd)
		if msgText != "" && msgErr {
			messageBox(hwnd, msgText, windowText, MB_OK|MB_ICONERROR)
		} else if msgText != "" && !msgErr {
			messageBox(hwnd, msgText, windowText, MB_OK|MB_ICONINFORMATION)
		}
		return 0
	case WM_CLOSE:
		if isRunning() {
			messageBox(hwnd, "正在处理，请等待完成后再关闭。", windowText, MB_OK|MB_ICONINFORMATION)
			return 0
		}
		saveCurrentWindowState(hwnd)
		destroyWindow(hwnd)
		return 0
	case WM_DESTROY:
		procKillTimer.Call(uintptr(hwnd), uiTimerID)
		ui.mu.Lock()
		if ui.controlBrush != 0 {
			deleteObject(ui.controlBrush)
			ui.controlBrush = 0
		}
		if ui.font != 0 {
			deleteObject(ui.font)
			ui.font = 0
		}
		ui.mu.Unlock()
		procPostQuitMessage.Call(0)
		return 0
	}
	return defWindowProc(hwnd, msg, wParam, lParam)
}

func startProcessing(hwnd syscall.Handle) {
	if isRunning() {
		return
	}
	root, err := selectedTargetDir()
	if err != nil {
		messageBox(hwnd, err.Error(), windowText, MB_OK|MB_ICONERROR)
		return
	}
	ui.mu.Lock()
	ui.running = true
	ui.phase = "prepare"
	ui.detail = "准备开始"
	ui.done = 0
	ui.total = 0
	ui.animTick = 0
	ui.message = ""
	ui.messageErr = false
	ui.mu.Unlock()
	setControlsEnabled(false)
	procSetTimer.Call(uintptr(hwnd), uiTimerID, uiTimerInterval, 0)
	updateTitle()
	invalidate(hwnd)

	go func() {
		summary, err := processWorkspace(root, func(ps progressState) {
			setProgressState(hwnd, ps)
		})
		if err != nil {
			finishProcessing(hwnd, true, err.Error())
			return
		}
		finishProcessing(hwnd, false, summary)
	}()
}

func finishProcessing(hwnd syscall.Handle, isErr bool, msg string) {
	ui.mu.Lock()
	ui.running = false
	ui.phase = "done"
	ui.detail = msg
	ui.message = msg
	ui.messageErr = isErr
	ui.mu.Unlock()
	setControlsEnabled(true)
	procPostMessage(hwnd, WM_APP_DONE, 0, 0)
}

func setProgressState(hwnd syscall.Handle, ps progressState) {
	ui.mu.Lock()
	ui.phase = ps.Phase
	ui.done = ps.Current
	ui.total = ps.Total
	ui.detail = ps.Detail
	ui.mu.Unlock()
	procPostMessage(hwnd, WM_APP_PROGRESS, 0, 0)
}

func createChildControls(hwnd syscall.Handle) {
	editClass, _ := syscall.UTF16PtrFromString("Edit")
	buttonClass, _ := syscall.UTF16PtrFromString("Button")
	browseText, _ := syscall.UTF16PtrFromString("浏览")

	edit, _, _ := procCreateWindowExW.Call(
		WS_EX_CLIENTEDGE,
		uintptr(unsafe.Pointer(editClass)),
		0,
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|ES_AUTOHSCROLL|WS_BORDER,
		0, 0, 0, 0,
		uintptr(hwnd), uintptr(ctrlPathEdit), uintptr(hInstance), 0,
	)
	browse, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(buttonClass)),
		uintptr(unsafe.Pointer(browseText)),
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_OWNERDRAW,
		0, 0, 0, 0,
		uintptr(hwnd), uintptr(ctrlBrowseBtn), uintptr(hInstance), 0,
	)

	ui.mu.Lock()
	ui.editHWND = syscall.Handle(edit)
	ui.browseHWND = syscall.Handle(browse)
	ui.mu.Unlock()
}

func setControlFont(hwnd syscall.Handle, font syscall.Handle) {
	if hwnd == 0 || font == 0 {
		return
	}
	procSendMessageW.Call(uintptr(hwnd), WM_SETFONT, uintptr(font), 1)
}

func setControlsEnabled(enabled bool) {
	ui.mu.Lock()
	edit := ui.editHWND
	browse := ui.browseHWND
	ui.mu.Unlock()
	enableWindow(edit, enabled)
	enableWindow(browse, enabled)
}

func enableWindow(hwnd syscall.Handle, enabled bool) {
	if hwnd == 0 {
		return
	}
	procEnableWindow.Call(uintptr(hwnd), uintptr(boolToUintptr(enabled)))
}

func boolToUintptr(v bool) uintptr {
	if v {
		return 1
	}
	return 0
}

func moveControl(hwnd syscall.Handle, rc RECT) {
	if hwnd == 0 {
		return
	}
	procMoveWindow.Call(
		uintptr(hwnd),
		uintptr(rc.Left),
		uintptr(rc.Top),
		uintptr(rc.Right-rc.Left),
		uintptr(rc.Bottom-rc.Top),
		1,
	)
}

func getEditText(hwnd syscall.Handle) string {
	if hwnd == 0 {
		return ""
	}
	r, _, _ := procGetWindowTextLengthW.Call(uintptr(hwnd))
	n := int(r)
	buf := make([]uint16, n+1)
	if n > 0 {
		procGetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	}
	return strings.TrimSpace(syscall.UTF16ToString(buf))
}

func setEditText(hwnd syscall.Handle, text string) {
	if hwnd == 0 {
		return
	}
	ptr, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	procSetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(ptr)))
}

func currentTargetDir() string {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	if ui.targetDir != "" {
		return ui.targetDir
	}
	return ""
}

func setCurrentTargetDir(dir string) {
	dir = strings.TrimSpace(dir)
	ui.mu.Lock()
	ui.targetDir = dir
	ui.mu.Unlock()
}

func selectedTargetDir() (string, error) {
	dir := getEditText(ui.editHWND)
	if dir == "" {
		dir = currentTargetDir()
	}
	if dir == "" {
		exeDir, err := executableDir()
		if err != nil {
			return "", fmt.Errorf("获取程序目录失败：%w", err)
		}
		dir = exeDir
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("目录无效：%w", err)
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("目录不存在：%s", abs)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("不是有效目录：%s", abs)
	}
	setEditText(ui.editHWND, abs)
	setCurrentTargetDir(abs)
	return abs, nil
}

func browseForDirectory(hwnd syscall.Handle, initial string) (string, bool) {
	title, _ := syscall.UTF16PtrFromString("选择要处理的目录")
	var displayName [32768]uint16
	bi := BROWSEINFO{
		HwndOwner:      hwnd,
		PszDisplayName: &displayName[0],
		LpszTitle:      title,
		UlFlags:        BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE,
	}
	pidl := procSHBrowseForFolderW.Call
	_ = pidl
	return browseForDirectoryWithInitial(hwnd, &bi, initial)
}

func browseForDirectoryWithInitial(hwnd syscall.Handle, bi *BROWSEINFO, initial string) (string, bool) {
	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(bi)))
	if pidl == 0 {
		return "", false
	}
	defer procCoTaskMemFree.Call(pidl)

	var path [32768]uint16
	if !shGetPathFromIDList(pidl, &path[0]) {
		return "", false
	}
	dir := syscall.UTF16ToString(path[:])
	if dir == "" {
		return "", false
	}
	return dir, true
}

func shGetPathFromIDList(pidl uintptr, pszPath *uint16) bool {
	r, _, _ := procSHGetPathFromIDListW.Call(pidl, uintptr(unsafe.Pointer(pszPath)))
	return r != 0
}

func browseForDirectoryDialog(hwnd syscall.Handle, initial string) (string, bool) {
	title, _ := syscall.UTF16PtrFromString("选择要处理的目录")
	var displayName [32768]uint16
	var initialPtr *uint16
	if initial != "" {
		initialPtr, _ = syscall.UTF16PtrFromString(initial)
	}

	bi := BROWSEINFO{
		HwndOwner:      hwnd,
		PszDisplayName: &displayName[0],
		LpszTitle:      title,
		UlFlags:        BIF_RETURNONLYFSDIRS | BIF_NEWDIALOGSTYLE,
		Lpfn:           syscall.NewCallback(browseFolderCallback),
		LParam:         uintptr(unsafe.Pointer(initialPtr)),
	}

	pidl, _, _ := procSHBrowseForFolderW.Call(uintptr(unsafe.Pointer(&bi)))
	if pidl == 0 {
		return "", false
	}
	defer procCoTaskMemFree.Call(pidl)

	var path [32768]uint16
	if !shGetPathFromIDList(pidl, &path[0]) {
		return "", false
	}
	dir := syscall.UTF16ToString(path[:])
	if dir == "" {
		return "", false
	}
	return dir, true
}

func browseFolderCallback(hwnd syscall.Handle, msg uint32, lParam, lpData uintptr) uintptr {
	if msg == BFFM_INITIALIZED && lpData != 0 {
		procSendMessageW.Call(uintptr(hwnd), BFFM_SETSELECTIONW, 1, lpData)
	}
	return 0
}

func paint(hwnd syscall.Handle) {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))
	if hdc == 0 {
		return
	}
	defer procEndPaint.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&ps)))

	client := getClientRect(hwnd)
	bg := newBrush(bgColor)
	fillRect(syscall.Handle(hdc), client, bg)
	deleteObject(bg)

	ui.mu.Lock()
	labelRc := ui.labelRect
	btn := ui.buttonRect
	pr := ui.progressRect
	running := ui.running
	pressed := ui.pressed
	phase := ui.phase
	detail := ui.detail
	done := ui.done
	total := ui.total
	animTick := ui.animTick
	font := ui.font
	ui.mu.Unlock()

	drawSectionLabel(syscall.Handle(hdc), font, labelRc, "处理目录")
	drawButton(syscall.Handle(hdc), font, btn, running, pressed)
	drawProgress(syscall.Handle(hdc), font, pr, phase, detail, done, total, animTick, running)
}

func drawButton(hdc syscall.Handle, font syscall.Handle, rc RECT, running, pressed bool) {
	color := uint32(buttonColor)
	if running {
		color = uint32(buttonOff)
	} else if pressed {
		color = uint32(buttonDown)
	}
	fill := newBrush(color)
	border := newPen(borderColor)
	oldBrush := selectObject(hdc, fill)
	oldPen := selectObject(hdc, border)
	roundRect(hdc, rc.Left, rc.Top, rc.Right, rc.Bottom, 12, 12)
	restoreObject(hdc, oldBrush)
	restoreObject(hdc, oldPen)
	deleteObject(fill)
	deleteObject(border)

	label := "开始"
	if running {
		label = "处理中..."
	}
	drawTextCentered(hdc, font, rc, label)
}

func drawBrowseButton(dis *DRAWITEMSTRUCT) {
	hdc := dis.Hdc
	rc := dis.RcItem
	color := uint32(buttonColor)
	if dis.ItemState&ODS_SELECTED != 0 {
		color = uint32(buttonDown)
	}
	fill := newBrush(color)
	border := newPen(borderColor)
	oldBrush := selectObject(hdc, fill)
	oldPen := selectObject(hdc, border)
	roundRect(hdc, rc.Left, rc.Top, rc.Right, rc.Bottom, 10, 10)
	restoreObject(hdc, oldBrush)
	restoreObject(hdc, oldPen)
	deleteObject(fill)
	deleteObject(border)

	drawTextCentered(hdc, ui.font, rc, "浏览")
}

func drawProgress(hdc syscall.Handle, font syscall.Handle, rc RECT, phase, detail string, done, total int, animTick uint32, running bool) {
	fill := newBrush(progressBg)
	border := newPen(borderColor)
	oldBrush := selectObject(hdc, fill)
	oldPen := selectObject(hdc, border)
	roundRect(hdc, rc.Left, rc.Top, rc.Right, rc.Bottom, 8, 8)
	restoreObject(hdc, oldBrush)
	restoreObject(hdc, oldPen)
	deleteObject(fill)
	deleteObject(border)

	innerW := rc.Right - rc.Left
	if innerW < 1 {
		return
	}

	switch phase {
	case "scan":
		segment := innerW / 4
		if segment < 24 {
			segment = 24
		}
		if segment > innerW {
			segment = innerW
		}
		travel := innerW - segment
		if travel < 1 {
			travel = 1
		}
		offset := int32((int(animTick) * 5) % int(travel))
		barRect := RECT{Left: rc.Left + offset, Top: rc.Top, Right: rc.Left + offset + segment, Bottom: rc.Bottom}
		bar := newBrush(uint32(progressBar))
		old := selectObject(hdc, bar)
		roundRect(hdc, barRect.Left, barRect.Top, barRect.Right, barRect.Bottom, 8, 8)
		restoreObject(hdc, old)
		deleteObject(bar)
	case "archive", "rename", "done":
		fillW := innerW
		if total > 0 {
			fillW = int32(int64(innerW) * int64(done) / int64(total))
			if fillW < 2 {
				fillW = 2
			}
		}
		if fillW > innerW {
			fillW = innerW
		}
		if fillW > 0 {
			barRect := RECT{Left: rc.Left, Top: rc.Top, Right: rc.Left + fillW, Bottom: rc.Bottom}
			bar := newBrush(uint32(progressBar))
			old := selectObject(hdc, bar)
			roundRect(hdc, barRect.Left, barRect.Top, barRect.Right, barRect.Bottom, 8, 8)
			restoreObject(hdc, old)
			deleteObject(bar)
			sheenW := int32(12)
			if sheenW > fillW {
				sheenW = fillW
			}
			if sheenW > 0 && fillW > 18 {
				sheenTravel := fillW - sheenW
				if sheenTravel < 1 {
					sheenTravel = 1
				}
				sheenX := int32((int(animTick) * 3) % int(sheenTravel))
				sheenRect := RECT{Left: rc.Left + sheenX, Top: rc.Top, Right: rc.Left + sheenX + sheenW, Bottom: rc.Bottom}
				sheenColor := uint32(0x4DB5F5)
				sheen := newBrush(sheenColor)
				oldSheen := selectObject(hdc, sheen)
				roundRect(hdc, sheenRect.Left, sheenRect.Top, sheenRect.Right, sheenRect.Bottom, 8, 8)
				restoreObject(hdc, oldSheen)
				deleteObject(sheen)
			}
		}
	}

	label := "准备中..."
	switch phase {
	case "scan":
		if detail != "" {
			label = "扫描中：" + detail
		} else {
			label = "扫描中"
		}
	case "archive":
		if total > 0 {
			label = fmt.Sprintf("压缩中：%d/%d", done, total)
		} else {
			label = "压缩中"
		}
		if detail != "" {
			label = label + "  " + detail
		}
	case "rename":
		if total > 0 {
			label = fmt.Sprintf("重命名中：%d/%d", done, total)
		} else {
			label = "重命名中"
		}
		if detail != "" {
			label = label + "  " + detail
		}
	case "done":
		if detail != "" {
			label = detail
		} else {
			label = "已完成"
		}
	default:
		if running {
			label = "处理中"
		}
	}
	drawTextCentered(hdc, font, rc, label)
}

func drawTextCentered(hdc syscall.Handle, font syscall.Handle, rc RECT, text string) {
	ptr, _ := syscall.UTF16PtrFromString(text)
	oldFont := selectObject(hdc, font)
	oldColor := setTextColor(hdc, whiteColor)
	oldBk := setBkMode(hdc, TRANSPARENT)
	drawText(hdc, ptr, rc, DT_CENTER|DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	restoreObject(hdc, oldFont)
	_ = setTextColor(hdc, oldColor)
	_ = setBkMode(hdc, oldBk)
}

func drawSectionLabel(hdc syscall.Handle, font syscall.Handle, rc RECT, text string) {
	if rc.Right <= rc.Left || rc.Bottom <= rc.Top {
		return
	}
	ptr, _ := syscall.UTF16PtrFromString(text)
	oldFont := selectObject(hdc, font)
	oldColor := setTextColor(hdc, 0xBDBDBD)
	oldBk := setBkMode(hdc, TRANSPARENT)
	drawText(hdc, ptr, rc, DT_VCENTER|DT_SINGLELINE|DT_END_ELLIPSIS)
	restoreObject(hdc, oldFont)
	_ = setTextColor(hdc, oldColor)
	_ = setBkMode(hdc, oldBk)
}

func updateLayout(hwnd syscall.Handle) {
	rc := getClientRect(hwnd)
	w := rc.Right - rc.Left
	h := rc.Bottom - rc.Top
	if w <= 0 || h <= 0 {
		return
	}
	marginX := int32(24)
	if w > 0 {
		if w/10 > marginX {
			marginX = w / 10
		}
		if marginX > 32 {
			marginX = 32
		}
	}

	rowW := w - 2*marginX
	if rowW < 320 {
		rowW = 320
	}
	labelH := int32(18)
	inputH := int32(30)
	browseW := int32(88)
	rowGap := int32(8)
	buttonH := int32(40)
	progressH := int32(56)
	gap := int32(12)
	inputW := rowW - browseW - rowGap
	if inputW < 160 {
		inputW = 160
		browseW = rowW - inputW - rowGap
		if browseW < 72 {
			browseW = 72
			inputW = rowW - browseW - rowGap
		}
	}
	if inputW < 160 {
		inputW = 160
	}
	if browseW < 72 {
		browseW = 72
	}

	totalH := labelH + 6 + inputH + gap + buttonH + gap + progressH
	top := (h - totalH) / 2
	if top < 36 {
		top = 36
	}
	rowX := (w - rowW) / 2
	labelY := top
	inputY := labelY + labelH + 6
	buttonY := inputY + inputH + gap
	progressY := buttonY + buttonH + gap

	ui.mu.Lock()
	ui.labelRect = RECT{Left: rowX, Top: labelY, Right: rowX + rowW, Bottom: labelY + labelH}
	ui.inputRect = RECT{Left: rowX, Top: inputY, Right: rowX + inputW, Bottom: inputY + inputH}
	ui.browseRect = RECT{Left: rowX + inputW + rowGap, Top: inputY, Right: rowX + inputW + rowGap + browseW, Bottom: inputY + inputH}
	ui.buttonRect = RECT{Left: rowX, Top: buttonY, Right: rowX + rowW, Bottom: buttonY + buttonH}
	ui.progressRect = RECT{Left: rowX, Top: progressY, Right: rowX + rowW, Bottom: progressY + progressH}
	edit := ui.editHWND
	browse := ui.browseHWND
	inputRc := ui.inputRect
	browseRc := ui.browseRect
	ui.mu.Unlock()

	moveControl(edit, inputRc)
	moveControl(browse, browseRc)
}

func getButtonRect() RECT {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	return ui.buttonRect
}

func isRunning() bool {
	ui.mu.Lock()
	defer ui.mu.Unlock()
	return ui.running
}

func pointInRect(x, y int32, rc RECT) bool {
	return x >= rc.Left && x < rc.Right && y >= rc.Top && y < rc.Bottom
}

func getClientRect(hwnd syscall.Handle) RECT {
	var rc RECT
	procGetClientRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)))
	return rc
}

func invalidate(hwnd syscall.Handle) {
	procInvalidateRect.Call(uintptr(hwnd), 0, 0)
}

func invalidateProgress(hwnd syscall.Handle) {
	ui.mu.Lock()
	rc := ui.progressRect
	ui.mu.Unlock()
	procInvalidateRect.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&rc)), 0)
}

func setWindowText(hwnd syscall.Handle, text string) error {
	ptr, err := syscall.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	procSetWindowTextW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(ptr)))
	return nil
}

func updateTitle() {
	ui.mu.Lock()
	running := ui.running
	phase := ui.phase
	done := ui.done
	total := ui.total
	detail := ui.detail
	msg := ui.message
	ui.mu.Unlock()

	title := windowText
	if running {
		switch phase {
		case "scan":
			if detail != "" {
				title = windowText + " - 扫描中"
			} else {
				title = windowText + " - 扫描中"
			}
		case "archive":
			if total > 0 {
				title = fmt.Sprintf("%s - 压缩中 %d/%d", windowText, done, total)
			} else {
				title = windowText + " - 压缩中"
			}
		case "rename":
			if total > 0 {
				title = fmt.Sprintf("%s - 重命名中 %d/%d", windowText, done, total)
			} else {
				title = windowText + " - 重命名中"
			}
		default:
			title = windowText + " - 处理中"
		}
	} else if msg != "" {
		title = windowText + " - " + msg
	}
	_ = setWindowText(mainHWND, title)
}

func newBrush(color uint32) syscall.Handle {
	h, _, _ := procCreateSolidBrush.Call(uintptr(color))
	return syscall.Handle(h)
}

func newPen(color uint32) syscall.Handle {
	h, _, _ := procCreatePen.Call(0, 1, uintptr(color))
	return syscall.Handle(h)
}

func deleteObject(h syscall.Handle) {
	if h != 0 {
		procDeleteObject.Call(uintptr(h))
	}
}

func fillRect(hdc syscall.Handle, rc RECT, brush syscall.Handle) {
	procFillRect.Call(uintptr(hdc), uintptr(unsafe.Pointer(&rc)), uintptr(brush))
}

func selectObject(hdc syscall.Handle, obj syscall.Handle) syscall.Handle {
	r, _, _ := procSelectObject.Call(uintptr(hdc), uintptr(obj))
	return syscall.Handle(r)
}

func restoreObject(hdc syscall.Handle, old syscall.Handle) {
	if old != 0 {
		procSelectObject.Call(uintptr(hdc), uintptr(old))
	}
}

func roundRect(hdc syscall.Handle, l, t, r, b, w, h int32) {
	procRoundRect.Call(uintptr(hdc), uintptr(l), uintptr(t), uintptr(r), uintptr(b), uintptr(w), uintptr(h))
}

func setTextColor(hdc syscall.Handle, color uint32) uint32 {
	r, _, _ := procSetTextColor.Call(uintptr(hdc), uintptr(color))
	return uint32(r)
}

func setBkMode(hdc syscall.Handle, mode int32) int32 {
	r, _, _ := procSetBkMode.Call(uintptr(hdc), uintptr(mode))
	return int32(r)
}

func setBkColor(hdc syscall.Handle, color uint32) uint32 {
	r, _, _ := procSetBkColor.Call(uintptr(hdc), uintptr(color))
	return uint32(r)
}

func drawText(hdc syscall.Handle, text *uint16, rc RECT, flags uint32) {
	procDrawTextW.Call(uintptr(hdc), uintptr(unsafe.Pointer(text)), uintptr(^uintptr(0)), uintptr(unsafe.Pointer(&rc)), uintptr(flags))
}

func createUIFont() syscall.Handle {
	fontName, _ := syscall.UTF16PtrFromString("Segoe UI")
	height := int32(-18)
	h, _, _ := procCreateFontW.Call(
		uintptr(height),
		0, 0, 0,
		400,
		0, 0, 0,
		0, 0, 0, 0, 0,
		uintptr(unsafe.Pointer(fontName)),
	)
	return syscall.Handle(h)
}

func messageBox(hwnd syscall.Handle, text, caption string, flags uint32) {
	t, _ := syscall.UTF16PtrFromString(text)
	c, _ := syscall.UTF16PtrFromString(caption)
	procMessageBoxW.Call(uintptr(hwnd), uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), uintptr(flags))
}

func applyWindowIcons(hwnd syscall.Handle) error {
	icon := loadIcon(1)
	if icon == 0 {
		icon = loadIcon(32512)
	}
	if icon == 0 {
		return nil
	}
	procSendMessageW.Call(uintptr(hwnd), wmSetIcon, iconBig, uintptr(icon))
	procSendMessageW.Call(uintptr(hwnd), wmSetIcon, iconSmall, uintptr(icon))
	return nil
}

func loadIcon(id int) syscall.Handle {
	h, _, _ := procLoadIconW.Call(uintptr(hInstance), uintptr(unsafe.Pointer(makeIntResource(id))))
	return syscall.Handle(h)
}

func loadCursor(id int) syscall.Handle {
	h, _, _ := procLoadCursorW.Call(0, uintptr(unsafe.Pointer(makeIntResource(id))))
	return syscall.Handle(h)
}

func makeIntResource(id int) *uint16 {
	return (*uint16)(unsafe.Pointer(uintptr(id)))
}

func enableDarkCaption(hwnd syscall.Handle) error {
	value := int32(1)
	size := unsafe.Sizeof(value)
	r, _, _ := procDwmSetWindowAttribute.Call(uintptr(hwnd), 20, uintptr(unsafe.Pointer(&value)), size)
	if r != 0 {
		procDwmSetWindowAttribute.Call(uintptr(hwnd), 19, uintptr(unsafe.Pointer(&value)), size)
	}
	return nil
}

func setAppUserModelID(id string) error {
	ptr, err := syscall.UTF16PtrFromString(id)
	if err != nil {
		return err
	}
	r, _, errCall := procSetCurrentProcessExplicitAppUserModelID.Call(uintptr(unsafe.Pointer(ptr)))
	if r == 0 {
		if errCall != syscall.Errno(0) {
			return errCall
		}
		return errors.New("设置应用图标ID失败")
	}
	return nil
}

func moduleHandle() syscall.Handle {
	r, _, _ := procGetModuleHandleW.Call(0)
	return syscall.Handle(r)
}

func executableDir() (string, error) {
	path, err := executablePath()
	if err != nil {
		return "", err
	}
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '\\' || path[i] == '/' {
			return path[:i], nil
		}
	}
	return "", errors.New("获取可执行文件路径失败")
}

func executablePath() (string, error) {
	buf := make([]uint16, 32768)
	r, _, err := procGetModuleFileNameW.Call(0, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r == 0 {
		if err != syscall.Errno(0) {
			return "", err
		}
		return "", errors.New("获取可执行文件路径失败")
	}
	return syscall.UTF16ToString(buf[:r]), nil
}

func initialWindowRect(st windowState) (int32, int32, int32, int32) {
	if st.W >= 420 && st.H >= 310 {
		return st.X, st.Y, st.W, st.H
	}
	const smCX = 0
	const smCY = 1
	cx, _, _ := procGetSystemMetrics.Call(smCX)
	cy, _, _ := procGetSystemMetrics.Call(smCY)
	w, h := int32(560), int32(340)
	x := int32(cx)/2 - w/2
	y := int32(cy)/2 - h/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	return x, y, w, h
}

func saveCurrentWindowState(hwnd syscall.Handle) {
	wp := WINDOWPLACEMENT{Length: uint32(unsafe.Sizeof(WINDOWPLACEMENT{}))}
	r, _, _ := procGetWindowPlacement.Call(uintptr(hwnd), uintptr(unsafe.Pointer(&wp)))
	if r == 0 {
		return
	}
	dir := getEditText(ui.editHWND)
	if dir == "" {
		dir = currentTargetDir()
	}
	_ = saveWindowState(windowState{
		X:         wp.RcNormalPosition.Left,
		Y:         wp.RcNormalPosition.Top,
		W:         wp.RcNormalPosition.Right - wp.RcNormalPosition.Left,
		H:         wp.RcNormalPosition.Bottom - wp.RcNormalPosition.Top,
		TargetDir: dir,
	})
}

func destroyWindow(hwnd syscall.Handle) {
	procDestroyWindow.Call(uintptr(hwnd))
}

func defWindowProc(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
	return r
}

func procPostMessage(hwnd syscall.Handle, msg uint32, wParam, lParam uintptr) {
	procPostMessageW.Call(uintptr(hwnd), uintptr(msg), wParam, lParam)
}
