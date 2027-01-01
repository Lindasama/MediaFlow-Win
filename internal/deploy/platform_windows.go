package deploy

import (
	"context"
	"errors"
	"fmt"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
	"mediaflow/internal/parser"
	"os"
	"strings"
	"syscall"
)

// Keep the service and Run value identifiers shared with existing installations.
const serviceName = "MediaFlow"
const runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

func executable() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, err := parser.Absolute(path)
	if err != nil {
		return "", err
	}
	_, err = parser.ReadPath(exe)
	return exe, err
}

func Desktop() bool { service, err := svc.IsWindowsService(); return err == nil && !service }

func Startup(change *bool) (enabled bool, err error) {
	if !Desktop() {
		return false, errors.New("仅桌面模式可设置登录启动")
	}
	exe, err := executable()
	if err != nil {
		return false, err
	}
	cmd := "\"" + exe + "\""
	if len(cmd) > 259 {
		return false, errors.New("程序路径过长，无法设置登录启动")
	}
	access := uint32(registry.QUERY_VALUE)
	if change != nil {
		access |= registry.SET_VALUE
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, access)
	if errors.Is(err, registry.ErrNotExist) {
		if change == nil || !*change {
			return false, nil
		}
		k, _, err = registry.CreateKey(registry.CURRENT_USER, runKey, access)
	}
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, k.Close()) }()
	v, _, err := k.GetStringValue(serviceName)
	if err != nil && !errors.Is(err, registry.ErrNotExist) {
		return false, err
	}
	enabled = err == nil
	if enabled && !strings.EqualFold(v, cmd) {
		return false, errors.New("已有其他同名登录启动项，未修改")
	}
	if change == nil || enabled == *change {
		return enabled, nil
	}
	if *change {
		return true, k.SetStringValue(serviceName, cmd)
	}
	return false, k.DeleteValue(serviceName)
}

type handler struct{ run func(context.Context) error }

func (h handler) Execute(_ []string, in <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- h.run(ctx) }()
	state := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	status <- state
	for {
		select {
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		case req, ok := <-in:
			if !ok || req.Cmd == svc.Stop || req.Cmd == svc.Shutdown {
				status <- svc.Status{State: svc.StopPending, WaitHint: 30000}
				cancel()
				if err := <-done; err != nil {
					return true, 1
				}
				return false, 0
			}
			if req.Cmd == svc.Interrogate {
				status <- state
			}
		}
	}
}

func Service(args []string, run func(context.Context) error) (err error) {
	if len(args) != 1 {
		return errors.New("usage: RinSort.exe service install|remove|start|stop")
	}
	if args[0] == "run" {
		return svc.Run(serviceName, handler{run})
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	m, err := mgr.Connect()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, m.Disconnect()) }()
	if args[0] == "install" {
		if strings.HasPrefix(exe, `\\`) {
			return errors.New("请在本地磁盘安装服务")
		}
		s, err := m.CreateService(serviceName, exe, mgr.Config{StartType: mgr.StartAutomatic, DisplayName: "RinSort · 凛序", Description: "RinSort 媒体整理服务", ServiceStartName: `NT AUTHORITY\LocalService`}, "service", "run")
		if err != nil {
			return err
		}
		return s.Close()
	}
	s, err := m.OpenService(serviceName)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	cfg, err := s.Config()
	if err != nil {
		return err
	}
	if !strings.EqualFold(cfg.BinaryPathName, syscall.EscapeArg(exe)+" service run") {
		return errors.New("服务路径与当前程序不一致")
	}
	switch args[0] {
	case "remove":
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State != svc.Stopped {
			return errors.New("请先停止服务")
		}
		return s.Delete()
	case "start":
		return s.Start()
	case "stop":
		_, err = s.Control(svc.Stop)
		return err
	default:
		return fmt.Errorf("未知服务命令 %q", args[0])
	}
}

func moveNew(from, to string) error {
	a, e := syscall.UTF16PtrFromString(from)
	if e != nil {
		return e
	}
	b, e := syscall.UTF16PtrFromString(to)
	if e != nil {
		return e
	}
	return syscall.MoveFile(a, b)
}
