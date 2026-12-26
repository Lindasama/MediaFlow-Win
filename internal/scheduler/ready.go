package scheduler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

const stableWindow = 3 * time.Second

var (
	errWriting = errors.New("source is still being written")
	errChanged = errors.New("source no longer matches detected size")
)

// Probe twice instead of denying the downloader write access for three seconds.
func probe(source database.Source) (info os.FileInfo, err error) {
	path, err := parser.ReadPath(source.Path)
	if err != nil {
		return nil, err
	}
	f, err := openReader(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err = f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() != source.Size {
		return nil, fmt.Errorf("%w: expected %d, found %d", errChanged, source.Size, info.Size())
	}
	return info, nil
}

func ready(ctx context.Context, source database.Source, window time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	start, err := probe(source)
	if err != nil {
		return err
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
	}
	end, err := probe(source)
	if err != nil {
		return err
	}
	if !os.SameFile(start, end) || !start.ModTime().Equal(end.ModTime()) {
		return errWriting
	}
	return nil
}
