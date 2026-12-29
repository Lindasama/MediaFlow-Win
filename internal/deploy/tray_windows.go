package deploy

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"runtime"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var user = windows.NewLazySystemDLL("user32.dll")
var notifyIcon = windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW")
var trayClass = windows.StringToUTF16Ptr("MediaFlowTrayWindow")
var trayProc = windows.NewCallback(onTrayMessage)
var trayWindows sync.Map

type trayWindow struct {
	port           int
	taskbarCreated uintptr
}

func lowIntegrity() (bool, error) {
	var data struct {
		label windows.Tokenmandatorylabel
		sid   [8 + 15*4]byte // SID header plus up to 15 subauthorities
	}
	var n uint32
	if err := windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenIntegrityLevel, (*byte)(unsafe.Pointer(&data)), uint32(unsafe.Sizeof(data)), &n); err != nil {
		return false, err
	}
	sid := data.label.Label.Sid
	if sid == nil || !sid.IsValid() || sid.SubAuthorityCount() == 0 {
		return false, errors.New("无法读取 Windows 进程完整性")
	}
	const mediumRID = 0x2000
	return sid.SubAuthority(uint32(sid.SubAuthorityCount()-1)) < mediumRID, nil
}

// Transparent PNG rendered from the MediaFlow mark in web/index.html.
//
//go:embed mediaflow.png
var trayLogo []byte

func mediaIcon() (uintptr, error) {
	if len(trayLogo) == 0 {
		return 0, errors.New("缺少 MediaFlow 托盘图标")
	}
	// Windows accepts PNG icon resources and scales the alpha channel along with the image.
	const iconVersion = 0x00030000
	icon, _, e := user.NewProc("CreateIconFromResourceEx").Call(
		uintptr(unsafe.Pointer(&trayLogo[0])), uintptr(len(trayLogo)), 1, iconVersion, 32, 32, 0,
	)
	if icon == 0 {
		return 0, fmt.Errorf("CreateIconFromResourceEx: %w", e)
	}
	return icon, nil
}

type windowClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type trayData struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, StateMask   uint32
	Info               [256]uint16
	Version            uint32
	Title              [64]uint16
	InfoFlags          uint32
	GUID               windows.GUID
	Balloon            uintptr
}
type point struct{ X, Y int32 }
type message struct {
	Window   uintptr
	ID       uint32
	W, L     uintptr
	Time     uint32
	Position point
	Private  uint32
}

const trayEvent = 0x8001
const trayReset = 0x8002

func onTrayMessage(hwnd, msg, w, l uintptr) uintptr {
	v, found := trayWindows.Load(hwnd)
	if found && msg == v.(trayWindow).taskbarCreated {
		if ok, _, e := user.NewProc("PostMessageW").Call(hwnd, trayReset, 0, 0); ok == 0 {
			log.Printf("重载托盘失败: %v", e)
		}
		return 0
	}
	switch msg {
	case 0x0010:
		user.NewProc("PostQuitMessage").Call(0)
		return 0
	case trayEvent:
		if l != 0x0202 && l != 0x0205 {
			return 0
		}
		if !found {
			return 0
		}
		port := v.(trayWindow).port
		path := ""
		if l == 0x0205 {
			path = "#settings"
		}
		link := windows.StringToUTF16Ptr(fmt.Sprintf("http://127.0.0.1:%d/%s", port, path))
		if err := windows.ShellExecute(windows.Handle(hwnd), nil, link, nil, nil, windows.SW_SHOWNORMAL); err != nil {
			log.Printf("打开控制台失败: %v", err)
		}
		return 0
	}
	result, _, _ := user.NewProc("DefWindowProcW").Call(hwnd, msg, w, l)
	return result
}

// A single native message loop runs for the lifetime of one desktop session.
func nativeTray(ctx context.Context, port int, report func(error)) (err error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	inst, _, e := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
	if inst == 0 {
		return fmt.Errorf("GetModuleHandleW: %w", e)
	}
	taskbar, _, e := user.NewProc("RegisterWindowMessageW").Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr("TaskbarCreated"))))
	if taskbar == 0 {
		return fmt.Errorf("RegisterWindowMessageW: %w", e)
	}
	wc := windowClass{Instance: inst, Proc: trayProc, Name: trayClass}
	wc.Size = uint32(unsafe.Sizeof(wc))
	atom, _, e := user.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&wc)))
	if atom == 0 {
		return fmt.Errorf("RegisterClassExW: %w", e)
	}
	defer func() {
		if v, _, e := user.NewProc("UnregisterClassW").Call(atom, inst); v == 0 {
			err = errors.Join(err, fmt.Errorf("UnregisterClassW: %w", e))
		}
	}()
	hwnd, _, e := user.NewProc("CreateWindowExW").Call(0, atom, 0, 0, 0, 0, 0, 0, 0, 0, inst, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", e)
	}
	trayWindows.Store(hwnd, trayWindow{port: port, taskbarCreated: taskbar})
	defer trayWindows.Delete(hwnd)
	defer func() {
		if v, _, e := user.NewProc("DestroyWindow").Call(hwnd); v == 0 {
			err = errors.Join(err, fmt.Errorf("DestroyWindow: %w", e))
		}
	}()
	icon, err := mediaIcon()
	if err != nil {
		return err
	}
	defer func() {
		if ok, _, e := user.NewProc("DestroyIcon").Call(icon); ok == 0 {
			err = errors.Join(err, fmt.Errorf("DestroyIcon: %w", e))
		}
	}()
	data := trayData{Window: hwnd, ID: 1, Flags: 7, Message: trayEvent, Icon: icon}
	data.Size = uint32(unsafe.Sizeof(data))
	copy(data.Tip[:], windows.StringToUTF16("MediaFlow · 左键打开控制台，右键打开设置"))
	register := func(reset bool) error {
		// A DPI change can also broadcast TaskbarCreated while the icon still exists.
		if reset {
			if ok, _, _ := notifyIcon.Call(1, uintptr(unsafe.Pointer(&data))); ok != 0 {
				return nil
			}
		}
		if ok, _, e := notifyIcon.Call(0, uintptr(unsafe.Pointer(&data))); ok == 0 {
			cause := fmt.Errorf("Shell_NotifyIconW(NIM_ADD): %w", e)
			if errors.Is(e, windows.ERROR_ACCESS_DENIED) {
				low, checkErr := lowIntegrity()
				if checkErr != nil {
					return errors.Join(cause, checkErr)
				}
				if low {
					return fmt.Errorf("%w (%v)", ErrTrayRestricted, cause)
				}
			}
			return cause
		}
		return nil
	}
	if err = register(false); err != nil {
		return err
	}
	report(nil)
	defer func() {
		if ok, _, e := notifyIcon.Call(2, uintptr(unsafe.Pointer(&data))); ok == 0 {
			err = errors.Join(err, fmt.Errorf("Shell_NotifyIconW(NIM_DELETE): %w", e))
		}
	}()
	stop := context.AfterFunc(ctx, func() {
		if ok, _, e := user.NewProc("PostMessageW").Call(hwnd, 0x0010, 0, 0); ok == 0 {
			log.Printf("tray stop: %v", e)
		}
	})
	defer stop()
	var m message
	for {
		v, _, e := user.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(v) == -1 {
			return fmt.Errorf("GetMessageW: %w", e)
		}
		if v == 0 {
			return nil
		}
		if m.Window == hwnd && m.ID == trayReset {
			if err = register(true); err != nil {
				return err
			}
			report(nil)
			continue
		}
		user.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
}
