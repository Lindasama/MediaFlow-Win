package deploy

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTrayRetriesAndStops(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	attempts := 0
	var reports []error
	transient := errors.New("Explorer starting")
	err := superviseTray(ctx, 8080, func(e error) { reports = append(reports, e) }, func(_ context.Context, port int, report func(error)) error {
		if port != 8080 {
			t.Fatal(port)
		}
		attempts++
		switch attempts {
		case 1:
			return transient
		case 2:
			report(nil)
			cancel()
			return nil
		default:
			t.Fatal("unexpected retry")
			return nil
		}
	}, time.Millisecond)
	if err != nil || attempts != 2 || len(reports) != 2 || reports[0] != transient || reports[1] != nil {
		t.Fatal(attempts, err, reports)
	}
}

func TestTrayPermissionFailureDoesNotLoop(t *testing.T) {
	var attempts int
	err := superviseTray(context.Background(), 8080, func(error) { t.Fatal("unnecessary retry") }, func(context.Context, int, func(error)) error {
		attempts++
		return errors.Join(ErrTrayRestricted, errors.New("access denied"))
	}, time.Millisecond)
	if !errors.Is(err, ErrTrayRestricted) || attempts != 1 {
		t.Fatal(attempts, err)
	}
}

func TestTrayCanStopDuringRetryDelay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- superviseTray(ctx, 8080, func(error) { cancel() }, func(context.Context, int, func(error)) error { return errors.New("not ready") }, time.Minute)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("tray did not stop")
	}
}
