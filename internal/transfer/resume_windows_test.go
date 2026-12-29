package transfer

import (
	"context"
	"errors"
	"testing"
)

func TestResumeVerifiedPrefix(t *testing.T) {
	for _, corrupt := range []bool{false, true} {
		x := libraryFixture(t)
		x.e.resume = true
		ctx := context.Background()
		in, m := x.prepare(1, 1, "WEB-DL", true)
		if _, err := x.db.ClaimTransfer(ctx, 1, in.source, m); err != nil {
			t.Fatal(err)
		}
		c := &claim{db: x.db, record: x.record(1)}
		b := planForTest(t, x.e, in)
		partial, cancel := context.WithCancel(ctx)
		_, err := b.attempt(partial, func(p Progress) {
			if p.Bytes >= 9 {
				cancel()
			}
		}, c)
		cancel()
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		part := b.video + ".part"
		if string(read(t, part)) != "new-video" {
			t.Fatal("part missing")
		}
		prefix := "new-"
		if corrupt {
			prefix = "nope"
		}
		put(t, part, []byte(prefix))
		var resumed int64
		b = planForTest(t, x.e, in)
		_, err = b.attempt(ctx, func(p Progress) { resumed = max(resumed, p.Resumed) }, c)
		if corrupt {
			if !errors.Is(err, ErrConflict) || string(read(t, part)) != "nope" {
				t.Fatal(err)
			}
			missing(t, b.video)
		} else {
			if err != nil || resumed != 4 || string(read(t, b.video)) != "new-video" {
				t.Fatal(resumed, err)
			}
			missing(t, part)
		}
		if string(read(t, in.source)) != "new-video" {
			t.Fatal("source changed")
		}
	}
}
