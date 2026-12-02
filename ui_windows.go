//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// The setup window uses ordinary Win32 controls. No interpreter, script,
// downloaded UI code or third-party UI runtime is needed.
var (
	uiUser32   = syscall.NewLazyDLL("user32.dll")
	uiKernel32 = syscall.NewLazyDLL("kernel32.dll")
	uiGDI32    = syscall.NewLazyDLL("gdi32.dll")
	uiCurrent  *companionWindow
	uiWndProc  = syscall.NewCallback(companionWindowProc)
)

const (
	uiClassName = "RiftboardCompanionSetup"
	uiWMCreate  = 0x0001
	uiWMDestroy = 0x0002
	uiWMClose   = 0x0010
	uiWMCommand = 0x0111
	uiWMTimer   = 0x0113
	uiWMDPI     = 0x02e0
	uiWMResult  = 0x8001

	uiIDChannel = 101
	uiIDURL     = 102
	uiIDToken   = 103
	uiIDStartup = 104
	uiIDSave    = 110
	uiIDStop    = 111
	uiIDCheck   = 112
	uiIDDisable = 113
	uiIDShow    = 114
	uiIDRegion  = 105

	uiWSChild   = 0x40000000
	uiWSVisible = 0x10000000
	uiWSTabstop = 0x00010000
	uiWSBorder  = 0x00800000
)

type uiPoint struct{ X, Y int32 }
type uiRect struct{ Left, Top, Right, Bottom int32 }
type uiMessage struct {
	Window  uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Point   uiPoint
	Private uint32
}
type uiWindowClass struct {
	Size       uint32
	Style      uint32
	WindowProc uintptr
	ClassExtra int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSmall  uintptr
}
type uiControl struct {
	window uintptr
	x, y   int
	w, h   int
	title  bool
}
type uiResult struct {
	message string
	err     error
	refresh bool
}
type companionWindow struct {
	window    uintptr
	instance  uintptr
	font      uintptr
	titleFont uintptr
	dpi       int
	controls  []uiControl
	channel   uintptr
	url       uintptr
	token     uintptr
	region    uintptr
	startup   uintptr
	status    uintptr
	save      uintptr
	stop      uintptr
	check     uintptr
	disable   uintptr
	show      uintptr
	pollMS    int
	busy      bool
	lastError string
	ctx       context.Context
	cancel    context.CancelFunc
	results   chan uiResult
}

func uiUTF16(s string) *uint16 {
	p, _ := syscall.UTF16PtrFromString(strings.ReplaceAll(s, "\x00", ""))
	return p
}

//go:uintptrescapes
func uiCall(name string, args ...uintptr) uintptr {
	r, _, _ := uiUser32.NewProc(name).Call(args...)
	return r
}

func uiSetText(window uintptr, s string) {
	uiCall("SetWindowTextW", window, uintptr(unsafe.Pointer(uiUTF16(s))))
}

func uiText(window uintptr, max int) string {
	n := uiCall("GetWindowTextLengthW", window)
	if n > uintptr(max) {
		n = uintptr(max)
	}
	buf := make([]uint16, n+1)
	uiCall("GetWindowTextW", window, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	return syscall.UTF16ToString(buf)
}

func (u *companionWindow) scale(v int) int { return (v*u.dpi + 48) / 96 }

func (u *companionWindow) control(class, text string, style uint32, id, x, y, width, height int, title bool) uintptr {
	h := uiCall("CreateWindowExW", 0, uintptr(unsafe.Pointer(uiUTF16(class))), uintptr(unsafe.Pointer(uiUTF16(text))),
		uintptr(style|uiWSChild|uiWSVisible), uintptr(u.scale(x)), uintptr(u.scale(y)), uintptr(u.scale(width)), uintptr(u.scale(height)),
		u.window, uintptr(id), u.instance, 0)
	if h == 0 {
		u.lastError = "Windows could not create a setup control."
		return 0
	}
	u.controls = append(u.controls, uiControl{window: h, x: x, y: y, w: width, h: height, title: title})
	return h
}

func (u *companionWindow) label(text string, x, y, width, height int, title bool) uintptr {
	return u.control("STATIC", text, 0x0080, 0, x, y, width, height, title) // SS_NOPREFIX preserves literal ampersands
}

func (u *companionWindow) edit(id, y, max int, password bool) uintptr {
	style := uint32(uiWSTabstop | uiWSBorder | 0x0080) // ES_AUTOHSCROLL
	if password {
		style |= 0x0020 // ES_PASSWORD
	}
	h := u.control("EDIT", "", style, id, 24, y, 612, 30, false)
	uiCall("SendMessageW", h, 0x00c5, uintptr(max), 0) // EM_LIMITTEXT
	return h
}

func (u *companionWindow) createControls() {
	u.label("RIFTBOARD", 24, 20, 610, 36, true)
	u.label("League of Legends companion  ·  "+version, 25, 60, 610, 25, false)
	u.label("Twitch broadcaster ID", 24, 105, 610, 23, false)
	u.channel = u.edit(uiIDChannel, 130, 20, false)
	u.label("Backend HTTPS address", 24, 175, 610, 23, false)
	u.url = u.edit(uiIDURL, 200, 2048, false)
	u.label("Companion token", 24, 245, 610, 23, false)
	u.token = u.edit(uiIDToken, 270, 256, true)
	u.show = u.control("BUTTON", "Show token", uiWSTabstop|0x0003, uiIDShow, 24, 308, 160, 26, false)
	u.label("League server (used for viewers’ OP.GG profile links)", 24, 348, 610, 23, false)
	// CBS_DROPDOWNLIST | WS_VSCROLL; the height includes the open list.
	u.region = u.control("COMBOBOX", "", uiWSTabstop|0x0003|0x00200000, uiIDRegion, 24, 373, 612, 320, false)
	for _, r := range leagueRegions {
		uiCall("SendMessageW", u.region, 0x0143, 0, uintptr(unsafe.Pointer(uiUTF16(r.Label)))) // CB_ADDSTRING
	}
	u.startup = u.control("BUTTON", "Start the companion when I sign in to Windows", uiWSTabstop|0x0003, uiIDStartup, 24, 415, 612, 28, false)
	u.control("BUTTON", "Companion status", 0x0007, 0, 24, 459, 612, 92, false)
	u.status = u.label("Not running. Enter your settings, then choose Save & Start.", 40, 486, 580, 54, false)
	u.save = u.control("BUTTON", "Save && Start", uiWSTabstop|0x0001, uiIDSave, 24, 571, 188, 38, false)
	u.stop = u.control("BUTTON", "Stop", uiWSTabstop, uiIDStop, 224, 571, 112, 38, false)
	u.check = u.control("BUTTON", "Check connection", uiWSTabstop, uiIDCheck, 348, 571, 288, 38, false)
	u.disable = u.control("BUTTON", "Disable Windows startup", uiWSTabstop, uiIDDisable, 24, 624, 242, 34, false)
	u.label("Closing this window leaves the companion running. Use Stop to end it.", 24, 678, 612, 42, false)
	u.fontsAndLayout()
	c, loadErr := loadSettings()
	// Retain non-secret details when DPAPI cannot unlock a copied settings file.
	uiSetText(u.channel, c.ChannelID)
	uiSetText(u.url, c.EBSURL)
	uiSetText(u.token, c.Token)
	// New installs (and settings saved before 1.5.0) default to NA.
	uiCall("SendMessageW", u.region, 0x014e, uintptr(regionIndex(normalizeRegion(c.Region))), 0) // CB_SETCURSEL
	if c.PollMS > 0 {
		u.pollMS = c.PollMS
	}
	if loadErr != nil && !errors.Is(loadErr, os.ErrNotExist) {
		uiSetText(u.status, "Saved settings could not be loaded. Enter your details again: "+loadErr.Error())
	}
	// New installations are opt-in. An existing user's registered choice is
	// preserved independently from the settings file or the presence of Run.
	if enabled, err := startupEnabled(); err == nil {
		if enabled {
			uiCall("SendMessageW", u.startup, 0x00f1, 1, 0) // BM_SETCHECK
		}
	} else {
		uiSetText(u.status, "Could not read Windows startup settings: "+err.Error())
	}
	uiCall("SetTimer", u.window, 1, 1500, 0)
	uiCall("SetFocus", u.channel)
}

func (u *companionWindow) fontsAndLayout() {
	oldFont, oldTitle := u.font, u.titleFont
	createFont := func(points, weight int) uintptr {
		// CreateFontW takes a negative character height rather than cell height.
		height := int32(-(points * u.dpi / 72))
		h, _, _ := uiGDI32.NewProc("CreateFontW").Call(uintptr(height), 0, 0, 0, uintptr(weight), 0, 0, 0, 1, 0, 0, 5, 0,
			uintptr(unsafe.Pointer(uiUTF16("Segoe UI"))))
		return h
	}
	u.font = createFont(10, 400)
	u.titleFont = createFont(20, 600)
	for _, c := range u.controls {
		font := u.font
		if c.title {
			font = u.titleFont
		}
		uiCall("SendMessageW", c.window, 0x0030, font, 1) // WM_SETFONT
		uiCall("MoveWindow", c.window, uintptr(u.scale(c.x)), uintptr(u.scale(c.y)), uintptr(u.scale(c.w)), uintptr(u.scale(c.h)), 1)
	}
	if oldFont != 0 {
		uiGDI32.NewProc("DeleteObject").Call(oldFont)
	}
	if oldTitle != 0 {
		uiGDI32.NewProc("DeleteObject").Call(oldTitle)
	}
}

func (u *companionWindow) input() (Config, error) {
	return validateConfig(Config{
		ChannelID: strings.TrimSpace(uiText(u.channel, 20)),
		EBSURL:    strings.TrimSpace(uiText(u.url, 2048)),
		Token:     strings.TrimSpace(uiText(u.token, 256)),
		PollMS:    u.pollMS,
		Region:    u.selectedRegion(),
	})
}

func (u *companionWindow) selectedRegion() string {
	i := int(int32(uiCall("SendMessageW", u.region, 0x0147, 0, 0))) // CB_GETCURSEL
	if i < 0 || i >= len(leagueRegions) {
		return defaultRegion
	}
	return leagueRegions[i].Platform
}

func (u *companionWindow) setBusy(b bool) {
	u.busy = b
	var enabled uintptr = 1
	if b {
		enabled = 0
	}
	for _, h := range []uintptr{u.channel, u.url, u.token, u.region, u.show, u.startup, u.save, u.stop, u.check, u.disable} {
		uiCall("EnableWindow", h, enabled)
	}
}

func (u *companionWindow) background(message string, action func(context.Context) uiResult) {
	if u.busy {
		return
	}
	u.setBusy(true)
	uiSetText(u.status, message)
	go func() {
		ctx, cancel := context.WithTimeout(u.ctx, 25*time.Second)
		defer cancel()
		result := action(ctx)
		select {
		case u.results <- result:
			uiCall("PostMessageW", u.window, uiWMResult, 0, 0)
		case <-u.ctx.Done():
		}
	}()
}

func (u *companionWindow) command(id int) {
	if u.busy {
		return
	}
	switch id {
	case uiIDShow:
		password := uintptr('*')
		if uiCall("SendMessageW", u.show, 0x00f0, 0, 0) == 1 { // BM_GETCHECK
			password = 0
		}
		uiCall("SendMessageW", u.token, 0x00cc, password, 0) // EM_SETPASSWORDCHAR
		uiCall("InvalidateRect", u.token, 0, 1)
	case uiIDSave:
		c, err := u.input()
		if err != nil {
			u.alert("Please check your settings", err.Error())
			return
		}
		enabled := uiCall("SendMessageW", u.startup, 0x00f0, 0, 0) == 1
		u.background("Saving settings and starting the companion…", func(ctx context.Context) uiResult {
			if err := saveSettings(c); err != nil {
				return uiResult{err: fmt.Errorf("could not save settings: %w", err)}
			}
			if err := setStartup(enabled); err != nil {
				return uiResult{err: fmt.Errorf("settings saved, but Windows startup could not be updated: %w", err)}
			}
			if err := stopSetupWorker(ctx); err != nil {
				return uiResult{err: err}
			}
			if err := startSetupWorker(ctx); err != nil {
				return uiResult{err: err}
			}
			return uiResult{message: "Companion started. Waiting for game data…", refresh: true}
		})
	case uiIDStop:
		u.background("Stopping the companion…", func(ctx context.Context) uiResult {
			if err := stopSetupWorker(ctx); err != nil {
				return uiResult{err: err}
			}
			return uiResult{message: "Stopped. You can close the window or start again later."}
		})
	case uiIDDisable:
		if err := setStartup(false); err != nil {
			u.alert("Windows startup could not be disabled", err.Error())
			return
		}
		uiCall("SendMessageW", u.startup, 0x00f1, 0, 0)
		uiSetText(u.status, "Windows startup is disabled. Use Stop if you also want to stop the current worker.")
	case uiIDCheck:
		// Connection checks need only an origin, never the actual user's token.
		c, err := validateConfig(Config{ChannelID: "0", EBSURL: strings.TrimSpace(uiText(u.url, 2048)), Token: "connection-check-placeholder", PollMS: 2000})
		if err != nil {
			u.alert("Please check the backend address", err.Error())
			return
		}
		u.background("Checking the backend HTTPS connection…", func(ctx context.Context) uiResult {
			client := backendHTTPClient()
			defer client.CloseIdleConnections()
			if err := healthCheck(ctx, c, client); err != nil {
				return uiResult{err: err}
			}
			return uiResult{message: "Backend is online. Save & Start, then enter a League match to verify live updates."}
		})
	}
}

func (u *companionWindow) alert(title, message string) {
	uiCall("MessageBoxW", u.window, uintptr(unsafe.Pointer(uiUTF16(message))), uintptr(unsafe.Pointer(uiUTF16(title))), 0x10)
}

func (u *companionWindow) refreshStatus() {
	if u.busy {
		return
	}
	running, err := setupWorkerRunning()
	if err != nil {
		uiSetText(u.status, "Could not read companion status: "+err.Error())
		return
	}
	f, err := os.Open(statusPath())
	if err != nil {
		if running {
			uiSetText(u.status, "Companion is starting. Waiting for its first status update…")
		}
		return
	}
	defer f.Close()
	var s Status
	if err := json.NewDecoder(io.LimitReader(f, 16*1024)).Decode(&s); err != nil {
		if running {
			uiSetText(u.status, "Companion is running. Waiting for a readable status update…")
		}
		return
	}
	if !running {
		if s.State == "error" {
			uiSetText(u.status, "Not running. Last error: "+s.Message)
		} else {
			uiSetText(u.status, "Not running. Choose Save & Start to resume.")
		}
		return
	}
	if time.Since(s.UpdatedAt) > 30*time.Second {
		uiSetText(u.status, "Companion is running; waiting for a fresh status update.")
		return
	}
	detail := strings.ToUpper(s.State) + ": " + s.Message
	if s.PID > 0 {
		detail += fmt.Sprintf("  [v%s · PID %d]", s.Version, s.PID)
	}
	uiSetText(u.status, detail)
}

func companionWindowProc(window uintptr, message uint32, wParam, lParam uintptr) uintptr {
	u := uiCurrent
	if u == nil {
		return uiCall("DefWindowProcW", window, uintptr(message), wParam, lParam)
	}
	switch message {
	case uiWMCreate:
		u.window = window
		u.createControls()
		return 0
	case uiWMCommand:
		if (wParam>>16)&0xffff == 0 { // BN_CLICKED
			u.command(int(wParam & 0xffff))
		}
		return 0
	case uiWMTimer:
		u.refreshStatus()
		return 0
	case uiWMResult:
		select {
		case result := <-u.results:
			u.setBusy(false)
			if result.err != nil {
				uiSetText(u.status, result.err.Error())
				u.alert("Riftboard Companion", result.err.Error())
			} else {
				uiSetText(u.status, result.message)
				if result.refresh {
					u.refreshStatus()
				}
			}
		default:
		}
		return 0
	case uiWMDPI:
		u.dpi = int(wParam & 0xffff)
		if u.dpi < 96 {
			u.dpi = 96
		}
		if lParam != 0 {
			// LPARAM points to memory owned by Windows, not the Go heap.
			var r uiRect
			uiKernel32.NewProc("RtlMoveMemory").Call(uintptr(unsafe.Pointer(&r)), lParam, unsafe.Sizeof(r))
			uiCall("SetWindowPos", window, 0, uintptr(r.Left), uintptr(r.Top), uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0x0014)
		}
		u.fontsAndLayout()
		return 0
	case 0x0138: // WM_CTLCOLORSTATIC
		uiGDI32.NewProc("SetBkColor").Call(wParam, uiCall("GetSysColor", 5))
		return uiCall("GetSysColorBrush", 5)
	case uiWMClose:
		if u.busy {
			uiCall("MessageBoxW", window, uintptr(unsafe.Pointer(uiUTF16("Please wait for the current action to finish before closing this window."))), uintptr(unsafe.Pointer(uiUTF16("Riftboard Companion"))), 0x40)
			return 0
		}
		uiCall("DestroyWindow", window)
		return 0
	case uiWMDestroy:
		u.cancel()
		uiCall("KillTimer", window, 1)
		uiGDI32.NewProc("DeleteObject").Call(u.font)
		uiGDI32.NewProc("DeleteObject").Call(u.titleFont)
		uiCall("PostQuitMessage", 0)
		return 0
	}
	return uiCall("DefWindowProcW", window, uintptr(message), wParam, lParam)
}

func setupWorkerRunning() (bool, error) {
	h, _, err := uiKernel32.NewProc("OpenMutexW").Call(0x00100000, 0, uintptr(unsafe.Pointer(uiUTF16("Local\\RiftboardLiveCompanion_v1"))))
	if h != 0 {
		uiKernel32.NewProc("CloseHandle").Call(h)
		return true, nil
	}
	if err == syscall.ERROR_FILE_NOT_FOUND {
		return false, nil
	}
	return false, fmt.Errorf("cannot inspect companion process lock: %w", err)
}

func stopSetupWorker(ctx context.Context) error {
	running, err := setupWorkerRunning()
	if err != nil {
		return err
	}
	if !running {
		return nil
	}
	if err := os.WriteFile(stopPath(), []byte("stop"), 0600); err != nil {
		return fmt.Errorf("could not request companion shutdown: %w", err)
	}
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return errors.New("the companion did not stop in time; use Stop and wait before trying again")
		case <-ticker.C:
			running, err = setupWorkerRunning()
			if err != nil {
				return err
			}
			if !running {
				return nil
			}
		}
	}
}

func startSetupWorker(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	running, err := setupWorkerRunning()
	if err != nil {
		return err
	}
	if running {
		return errors.New("another companion worker is still running; wait for it to stop")
	}
	// Only clear a stale marker after the old worker has released its lock.
	if err := os.Remove(stopPath()); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("could not clear the previous stop request: %w", err)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "--run")
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("could not start the companion: %w", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New("the companion process started but has not reported its status; check the companion log")
		case err := <-exited:
			if err != nil {
				return fmt.Errorf("the companion stopped during startup: %w", err)
			}
			return errors.New("the companion stopped during startup; check its last status and log")
		case <-ticker.C:
			running, err := setupWorkerRunning()
			if err != nil {
				return err
			}
			if running {
				return nil
			}
		}
	}
}

func setup() error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if p := uiUser32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		p.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	} else {
		uiCall("SetProcessDPIAware")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	u := &companionWindow{dpi: 96, pollMS: 1000, ctx: ctx, cancel: cancel, results: make(chan uiResult, 8)}
	if p := uiUser32.NewProc("GetDpiForSystem"); p.Find() == nil {
		if dpi, _, _ := p.Call(); dpi >= 96 {
			u.dpi = int(dpi)
		}
	}
	u.instance, _, _ = uiKernel32.NewProc("GetModuleHandleW").Call(0)
	uiCurrent = u
	defer func() { uiCurrent = nil }()
	cursor := uiCall("LoadCursorW", 0, 32512) // IDC_ARROW
	icon := uiCall("LoadIconW", u.instance, 1)
	if icon == 0 {
		icon = uiCall("LoadIconW", 0, 32512)
	}
	wc := uiWindowClass{Size: uint32(unsafe.Sizeof(uiWindowClass{})), WindowProc: uiWndProc, Instance: u.instance,
		Icon: icon, IconSmall: icon, Cursor: cursor, Background: 6, ClassName: uiUTF16(uiClassName)}
	if uiCall("RegisterClassExW", uintptr(unsafe.Pointer(&wc))) == 0 {
		return errors.New("Windows could not register the companion setup window")
	}
	defer uiCall("UnregisterClassW", uintptr(unsafe.Pointer(wc.ClassName)), u.instance)
	const windowStyle = 0x00ca0000 // WS_CAPTION | WS_SYSMENU | WS_MINIMIZEBOX
	r := uiRect{Right: int32(u.scale(660)), Bottom: int32(u.scale(730))}
	uiCall("AdjustWindowRectEx", uintptr(unsafe.Pointer(&r)), windowStyle, 0, 0x00010000)
	window := uiCall("CreateWindowExW", 0x00010000, uintptr(unsafe.Pointer(wc.ClassName)), uintptr(unsafe.Pointer(uiUTF16("Riftboard Companion "+version))),
		windowStyle, 0x80000000, 0x80000000, uintptr(r.Right-r.Left), uintptr(r.Bottom-r.Top), 0, 0, u.instance, 0)
	if window == 0 {
		return errors.New("Windows could not open the companion setup window")
	}
	if u.lastError != "" {
		uiCall("DestroyWindow", window)
		return errors.New(u.lastError)
	}
	uiCall("ShowWindow", window, 5)
	uiCall("UpdateWindow", window)
	var msg uiMessage
	for {
		result, _, err := uiUser32.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(result) == -1 {
			return fmt.Errorf("Windows message loop failed: %w", err)
		}
		if result == 0 {
			break
		}
		if uiCall("IsDialogMessageW", window, uintptr(unsafe.Pointer(&msg))) == 0 {
			uiCall("TranslateMessage", uintptr(unsafe.Pointer(&msg)))
			uiCall("DispatchMessageW", uintptr(unsafe.Pointer(&msg)))
		}
	}
	return nil
}
