package transfer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"mediaflow/internal/database"
)

const bufferSize = 16 << 20

// Progress counts actual bytes across the video, metadata and subtitle files.
// Percent reaches 100 only once the video has its final name.
type Progress struct {
	Status             database.Status
	Target             string
	Bytes, Total       int64
	Percent, MBps      float64
	Elapsed, Remaining time.Duration
	RetryAt            time.Time
}

type meter struct {
	Progress
	start, last time.Time
	previous    int64
	report      func(Progress)
}

func (m *meter) emit() {
	if m.report != nil {
		m.report(m.Progress)
	}
}

func (m *meter) advance(n int) {
	m.Bytes += int64(n)
	now := time.Now()
	m.Elapsed = now.Sub(m.start)
	m.Percent = min(99.99, 100*float64(m.Bytes)/float64(m.Total))
	if elapsed := now.Sub(m.last); elapsed > 0 {
		rate := float64(m.Bytes-m.previous) / elapsed.Seconds()
		if rate > 0 {
			m.MBps = rate / (1 << 20)
			m.Remaining = time.Duration(float64(m.Total-m.Bytes) / rate * float64(time.Second))
		}
		if elapsed >= time.Second {
			m.last = now
			m.previous = m.Bytes
		}
	}
	m.emit()
}

// Deliberately hide *os.File.ReadFrom and WriteTo: either fast path would
// bypass io.CopyBuffer's 16 MiB buffer and the per-write progress callback.
type countedWriter struct {
	ctx   context.Context
	dst   io.Writer
	meter *meter
}

func (w countedWriter) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.dst.Write(p)
	if n > 0 {
		w.meter.advance(n)
	}
	if err == nil {
		err = w.ctx.Err()
	}
	return n, err
}

func (i *item) copyPart(ctx context.Context, buf []byte, m *meter, txn *fileTxn) (err error) {
	if err = ctx.Err(); err != nil {
		return err
	}
	src, err := os.Open(i.source)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, src.Close()) }()
	info, err := src.Stat()
	if err != nil {
		return err
	}
	if !i.unchanged(info) {
		return fmt.Errorf("input changed before transfer: %s", i.source)
	}
	dst, err := os.OpenFile(i.target+".part", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if err = txn.stage(ctx, dst); err != nil {
		return errors.Join(err, dst.Close(), removeOwned(i.target+".part"))
	}
	defer func() { err = errors.Join(err, dst.Close()) }()
	n, err := io.CopyBuffer(countedWriter{ctx, dst, m}, io.LimitReader(src, i.info.Size()), buf)
	if err != nil {
		return err
	}
	if n != i.info.Size() {
		return fmt.Errorf("%s: %w", i.source, io.ErrUnexpectedEOF)
	}
	return dst.Sync()
}

func (i *item) unchanged(info os.FileInfo) bool {
	return info.Mode().IsRegular() && info.Size() == i.info.Size() && info.ModTime().Equal(i.info.ModTime()) && os.SameFile(i.info, info)
}

func (i *item) verify() error {
	info, err := os.Lstat(i.source)
	if err != nil {
		return err
	}
	if !i.unchanged(info) {
		return fmt.Errorf("input changed during transfer: %s", i.source)
	}
	part, err := os.Lstat(i.target + ".part")
	if err != nil {
		return err
	}
	if !part.Mode().IsRegular() || part.Size() != info.Size() {
		return fmt.Errorf("verification failed for %s: expected %d bytes, found %d", i.target, info.Size(), part.Size())
	}
	i.modified = part.ModTime().UnixNano()
	return nil
}
