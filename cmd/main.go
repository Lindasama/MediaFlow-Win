package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/database"
	"mediaflow/internal/deploy"
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
	"mediaflow/internal/server"
	"mediaflow/internal/storage"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(args []string) (err error) {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := parser.Absolute(filepath.Dir(exe))
	if err != nil {
		return err
	}
	if len(args) > 0 && args[0] == "service" {
		return deploy.Service(args[1:], func(ctx context.Context) error { return runApp(ctx, dir, false) })
	}
	if len(args) == 1 && args[0] == "paused" {
		return runApp(context.Background(), dir, true)
	}
	if len(args) > 0 {
		if args[0] != "notify" {
			return errors.New("usage: MediaFlow.exe [notify --path ... --root ... --name ... --category ... --hash ... --token ...]")
		}
		return notify(dir, args[1:])
	}
	return runApp(context.Background(), dir, false)
}

func runApp(parent context.Context, dir string, paused bool) (err error) {
	var update *deploy.Package
	defer func() {
		if update != nil && err == nil {
			err = update.Apply(dir)
			if err != nil {
				logs, e := parser.StateDir(dir, "logs")
				if e == nil {
					e = parser.StateWrite(filepath.Join(logs, "update-error.log"), []byte(err.Error()))
				}
				err = errors.Join(err, e)
			}
		}
	}()
	c, err := config.Load(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("load config: %w", err)
	}
	unlock, err := storage.Lock(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, unlock()) }()
	defer func() {
		if err == nil {
			return
		}
		folder, e := parser.StateDir(dir, "logs")
		if e == nil {
			e = parser.StateWrite(filepath.Join(folder, "startup-error.log"), []byte(time.Now().Format(time.RFC3339)+"\n"+err.Error()+"\n"))
		}
		err = errors.Join(err, e)
	}()
	ctx, stop := signal.NotifyContext(parent, os.Interrupt)
	defer stop()
	bind := c.ListenAddress()
	listener, err := net.Listen("tcp4", bind)
	if err != nil {
		return fmt.Errorf("listen for qBittorrent: %w", err)
	}
	c, err = storage.Initialize(ctx, dir)
	if err == nil && c.ListenAddress() != bind {
		err = errors.New("启动期间监听地址变化，请重新启动")
	}
	if err != nil {
		return errors.Join(err, listener.Close())
	}
	return serveApp(ctx, listener, dir, c, paused, &update)
}

func address(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

func serve(ctx context.Context, listener net.Listener, dir string, c config.Config) (err error) {
	var update *deploy.Package
	return serveApp(ctx, listener, dir, c, false, &update)
}
func serveApp(ctx context.Context, listener net.Listener, dir string, c config.Config, paused bool, update **deploy.Package) (err error) {
	for {
		var app *server.App
		err = serveSession(ctx, listener, dir, c, paused, &app)
		if app == nil {
			return err
		}
		select {
		case <-app.Changed:
		default:
			return err
		}
		if ctx.Err() != nil || app.Shutdown {
			if ctx.Err() == nil {
				*update = app.Upgrade
			}
			if app.Next != nil {
				err = errors.Join(err, app.Next.Close())
			}
			return err
		}
		if err != nil {
			log.Printf("previous session: %v", err)
		}
		c, listener = app.NextConfig, app.Next
		paused = app.Paused()
		if listener == nil {
			listener, err = net.Listen("tcp4", c.ListenAddress())
			if err != nil {
				return err
			}
		}
	}
}

func serveSession(ctx context.Context, listener net.Listener, dir string, c config.Config, paused bool, current **server.App) (err error) {
	c.AppDir = dir
	// The HTTP server assumes ownership of the listener only after setup.
	defer func() {
		if closeErr := listener.Close(); closeErr != nil && !errors.Is(closeErr, net.ErrClosed) {
			err = errors.Join(err, closeErr)
		}
	}()
	db, err := database.Open(ctx, config.DatabasePath(dir, c.Hybrid))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	restored, err := db.FinishRestore(ctx, dir, &c)
	if err != nil {
		return fmt.Errorf("应用恢复配置失败: %w", err)
	}
	if restored {
		paused = true
	}
	if !c.Hybrid {
		values, err := c.Values()
		if err != nil {
			return err
		}
		if err = db.SaveSettings(ctx, values); err != nil {
			return fmt.Errorf("save settings: %w", err)
		}
	}
	queue, err := scheduler.New(c, db)
	if err != nil {
		return fmt.Errorf("initialize scheduler: %w", err)
	}
	if paused {
		queue.Pause(true)
	}
	app, err := server.New(dir, c, db, queue)
	if err != nil {
		return err
	}
	*current = app
	defer app.CloseScans()
	server := &http.Server{
		Addr: c.ListenAddress(), Handler: app,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	work, stop := context.WithCancel(ctx)
	if c.Tray {
		done := make(chan struct{})
		go func() {
			defer close(done)
			app.RunTray(work)
		}()
		defer func() { stop(); <-done }()
	}
	maintenance := make(chan struct{})
	go func() { defer close(maintenance); app.RunData(work) }()
	defer func() { stop(); <-maintenance }()
	defer stop()
	httpDone := make(chan error, 1)
	queueDone := make(chan error, 1)
	go func() { queueDone <- queue.Run(work) }()
	go func() { httpDone <- server.Serve(listener) }()
	select {
	case err = <-httpDone:
		stop()
		return errors.Join(err, <-queueDone)
	case err = <-queueDone:
		queueDone = nil
	case <-app.Changed:
	case <-ctx.Done():
	}
	stop()
	closing, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if closeErr := server.Shutdown(closing); closeErr != nil {
		err = errors.Join(err, closeErr, server.Close())
	}
	if listenErr := <-httpDone; !errors.Is(listenErr, http.ErrServerClosed) {
		err = errors.Join(err, listenErr)
	}
	if queueDone != nil {
		err = errors.Join(err, <-queueDone)
	}
	app.CloseScans()
	<-maintenance
	return app.ApplyRestore(ctx, err)
}
