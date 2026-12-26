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
	"mediaflow/internal/parser"
	"mediaflow/internal/scheduler"
	"mediaflow/internal/server"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}

func run(args []string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := parser.Absolute(filepath.Dir(exe))
	if err != nil {
		return err
	}
	if len(args) > 0 {
		if args[0] != "notify" {
			return errors.New("usage: MediaFlow.exe [notify --path ... --root ... --name ... --category ... --hash ... --token ...]")
		}
		return notify(dir, args[1:])
	}
	c, err := config.LoadOrCreate(dir)
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	listener, err := net.Listen("tcp4", c.ListenAddress())
	if err != nil {
		return fmt.Errorf("listen for qBittorrent: %w", err)
	}
	return serve(ctx, listener, dir, c)
}

func address(port int) string { return fmt.Sprintf("127.0.0.1:%d", port) }

func serve(ctx context.Context, listener net.Listener, dir string, c config.Config) (err error) {
	paused := false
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
	db, err := database.Open(ctx, filepath.Join(dir, "mediaflow.db"))
	if err != nil {
		return fmt.Errorf("open database: %w", err)
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	values, err := c.Values()
	if err != nil {
		return err
	}
	if err = db.SaveSettings(ctx, values); err != nil {
		return fmt.Errorf("save settings: %w", err)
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
	server := &http.Server{
		Addr: c.ListenAddress(), Handler: app,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10,
	}
	work, stop := context.WithCancel(ctx)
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
	return err
}
