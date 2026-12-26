package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mediaflow/internal/config"
	"mediaflow/internal/parser"
	"mediaflow/internal/qbittorrent"
)

func notify(dir string, args []string) error {
	var n qbittorrent.Notification
	flags := flag.NewFlagSet("notify", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&n.Path, "path", "", "content path")
	flags.StringVar(&n.Root, "root", "", "root path")
	flags.StringVar(&n.Name, "name", "", "torrent name")
	flags.StringVar(&n.Category, "category", "", "torrent category")
	flags.StringVar(&n.Hash, "hash", "", "torrent hash")
	flags.StringVar(&n.Token, "token", "", "webhook token")
	if err := flags.Parse(args); err != nil || flags.NArg() != 0 || n.Path == "" || n.Token == "" {
		return errors.New("invalid notify arguments: --path and --token are required")
	}
	path, err := parser.Absolute(n.Path)
	if err != nil {
		return fmt.Errorf("notify path: %w", err)
	}
	c, err := config.Load(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("notify config: %w", err)
	}
	if err = postNotification(c.Port, n); err == nil {
		return nil
	}
	// Never create a log beside a source file, even if the application was
	// inadvertently installed inside the download tree.
	if parser.Within(path, dir) || strings.EqualFold(filepath.Dir(path), dir) {
		return err
	}
	if n.Root != "" {
		root, rootErr := parser.Absolute(n.Root)
		if rootErr != nil {
			return errors.Join(err, rootErr)
		}
		if parser.Within(root, dir) {
			return err
		}
	}
	logPath, pathErr := parser.AppFile(filepath.Join(dir, "notify_error.log"))
	if pathErr != nil {
		return errors.Join(err, pathErr)
	}
	f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if openErr != nil {
		return errors.Join(err, openErr)
	}
	_, writeErr := fmt.Fprintf(f, "%s notify: %v\n", time.Now().Format(time.RFC3339), err)
	return errors.Join(err, writeErr, f.Close())
}

func postNotification(port int, n qbittorrent.Notification) (err error) {
	data, err := json.Marshal(n)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://"+address(port)+qbittorrent.WebhookPath, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("webhook HTTP %d", res.StatusCode)
	}
	return nil
}
