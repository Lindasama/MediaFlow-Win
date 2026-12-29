package deploy

import (
	"context"
	"errors"
	"time"
)

// A low-integrity desktop cannot publish an icon to the normal Explorer session.
var ErrTrayRestricted = errors.New("Windows 以低完整性运行当前程序，无法注册托盘。请用资源管理器将便携包解压到下载目录和工作区以外的普通用户目录，再启动新目录中的 MediaFlow.exe")

type trayLoop func(context.Context, int, func(error)) error

// Keep the console available when Explorer is still starting. A process
// integrity mismatch persists until the application is relaunched from a normal directory.
func Tray(ctx context.Context, port int, report func(error)) error {
	return superviseTray(ctx, port, report, nativeTray, 2*time.Second)
}

func superviseTray(ctx context.Context, port int, report func(error), run trayLoop, initial time.Duration) error {
	delay := initial
	for ctx.Err() == nil {
		err := run(ctx, port, func(err error) {
			if err == nil {
				delay = initial
			}
			report(err)
		})
		if ctx.Err() != nil {
			return err
		}
		if errors.Is(err, ErrTrayRestricted) {
			return err
		}
		if err == nil {
			err = errors.New("Windows 托盘消息循环提前结束")
		}
		report(err)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		delay = min(30*time.Second, 2*delay)
	}
	return nil
}
