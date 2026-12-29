package transfer

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediaflow/internal/database"
	"mediaflow/internal/parser"
)

func checkedPlan(t *testing.T, x *mediaFixture, req LibraryRequest) (LibraryRequest, LibraryPlan) {
	t.Helper()
	plan, err := x.e.PlanLibrary(context.Background(), x.db, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Version = plan.Version
	req.Confirm = true
	return req, plan
}

func TestRepairSelectiveAndClear(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	r := x.publish(1, 1, "WEB-DL", true)
	sibling := x.publish(1, 2, "WEB-DL", true)
	files, err := x.db.Files(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	sub := strings.TrimSuffix(r.Target, filepath.Ext(r.Target)) + ".zh.srt"
	clear := LibraryRequest{Action: Clear, IDs: []int64{r.ID}}
	repair := LibraryRequest{Action: Repair, IDs: []int64{r.ID}}
	if err := os.Remove(native(t, sub)); err != nil {
		t.Fatal(err)
	}
	if _, err = x.e.PlanLibrary(ctx, x.db, clear); err == nil {
		t.Fatal("cleared for a subtitle")
	}
	_, plan := checkedPlan(t, x, repair)
	if plan.FileCount != 1 || plan.Items[0].MissingVideo {
		t.Fatal(plan)
	}
	if err = x.e.RepairItem(ctx, x.db, plan.Items[0], nil, nil); err != nil {
		t.Fatal(err)
	}
	read(t, sub)
	if err = os.Remove(native(t, r.Target)); err != nil {
		t.Fatal(err)
	}
	_, plan = checkedPlan(t, x, repair)
	if plan.FileCount != 1 || !plan.Items[0].MissingVideo {
		t.Fatal(plan)
	}
	put(t, r.Target, []byte("external"))
	if err = x.e.RepairItem(ctx, x.db, plan.Items[0], nil, nil); err == nil {
		t.Fatal("replaced destination")
	}
	if string(read(t, r.Target)) != "external" {
		t.Fatal("damaged destination")
	}
	if err = os.Remove(native(t, r.Target)); err != nil {
		t.Fatal(err)
	}
	if err = x.e.RepairItem(ctx, x.db, plan.Items[0], nil, nil); err != nil {
		t.Fatal(err)
	}
	if string(read(t, r.Target)) != "new-video" {
		t.Fatal("wrong restored video")
	}
	current, err := x.db.Files(ctx, r.ID)
	if err != nil || len(current) != len(files) {
		t.Fatal(err, current)
	}
	for i, f := range current {
		if f.Path != sub && i != 0 && f.Modified != files[i].Modified {
			t.Fatal("overwrote existing files", f)
		}
	}
	if err = os.Remove(native(t, r.Target)); err != nil {
		t.Fatal(err)
	}
	req, _ := checkedPlan(t, x, clear)
	put(t, r.Target, []byte("reappeared"))
	if err = x.e.RemoveBatch(ctx, x.db, req, nil); err == nil {
		t.Fatal("stale clearance succeeded")
	}
	if err = os.Remove(native(t, r.Target)); err != nil {
		t.Fatal(err)
	}
	if err = x.e.RemoveBatch(ctx, x.db, req, nil); err != nil {
		t.Fatal(err)
	}
	read(t, sub)
	read(t, r.Source)
	read(t, sibling.Target)
	if list, err := x.db.Exclusions(ctx); err != nil || len(list) > 0 {
		t.Fatal(list, err)
	}
	if n, err := x.db.DiscoverScan(ctx, []database.Source{{Path: r.Source, Size: r.Size}}); err != nil || n != 1 {
		t.Fatal("cannot rediscover", n, err)
	}
}

func TestBatchUndoScopeAndRecovery(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	a := x.publish(1, 1, "WEB-DL", true)
	b := x.publish(1, 2, "WEB-DL", true)
	c := x.publish(2, 1, "WEB-DL", true)
	d := x.publish(2, 2, "BDRip", false)
	n := 1
	req, plan := checkedPlan(t, x, LibraryRequest{Action: UndoBatch, Provider: a.Provider, ID: a.MetadataID, Season: &n})
	if len(plan.Items) != 2 || plan.FileCount != 6 {
		t.Fatal(plan)
	}
	// A late .undo collision must reverse earlier quarantines and leave the database alone.
	put(t, b.Target+".undo", []byte("other"))
	if err := x.e.RemoveBatch(ctx, x.db, req, nil); err == nil {
		t.Fatal("ignored collision")
	}
	if string(read(t, b.Target+".undo")) != "other" {
		t.Fatal("removed unrelated file")
	}
	read(t, a.Target)
	read(t, b.Target)
	if list, err := x.db.Exclusions(ctx); err != nil || len(list) > 0 {
		t.Fatal(list, err)
	}
	if err := os.Remove(native(t, b.Target+".undo")); err != nil {
		t.Fatal(err)
	}
	if err := x.e.RemoveBatch(ctx, x.db, req, nil); err != nil {
		t.Fatal(err)
	}
	missing(t, a.Target)
	missing(t, b.Target)
	missing(t, filepath.Dir(a.Target))
	read(t, c.Target)
	read(t, d.Target)
	read(t, filepath.Join(filepath.Dir(filepath.Dir(c.Target)), "poster.jpg"))
	if list, err := x.db.Exclusions(ctx); err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	req, plan = checkedPlan(t, x, LibraryRequest{Action: UndoBatch, Provider: c.Provider, ID: c.MetadataID})
	if len(plan.Items) != 2 || len(plan.libraries) != 2 {
		t.Fatal(plan)
	}
	op := database.FileJournal{Kind: database.BatchRemove, Record: plan.Items[0].Record, Members: []database.Record{plan.Items[1].Record}, Libraries: plan.libraries}
	if err := x.db.BeginFiles(ctx, &op); err != nil {
		t.Fatal(err)
	}
	tx := fileTxn{db: x.db, log: op}
	for _, ch := range plan.changes {
		f := ch.Before[0]
		if err := tx.move(ctx, native(t, f.Path), native(t, f.Path+".undo"), f.Size, f.Modified); err != nil {
			t.Fatal(err)
		}
	}
	if err := x.e.Recover(ctx, x.db); err != nil {
		t.Fatal(err)
	}
	read(t, c.Target)
	read(t, d.Target)
	if err := x.e.RemoveBatch(ctx, x.db, req, nil); err != nil {
		t.Fatal(err)
	}
	missing(t, c.Target)
	missing(t, d.Target)
	missing(t, filepath.Dir(filepath.Dir(c.Target)))
	missing(t, filepath.Dir(filepath.Dir(d.Target)))
	for _, r := range []database.Record{a, b, c, d} {
		read(t, r.Source)
	}
	if list, err := x.db.Exclusions(ctx); err != nil || len(list) != 4 {
		t.Fatal(list, err)
	}
}

func TestMissingLibraryRootIsNotLoss(t *testing.T) {
	ctx := context.Background()
	x := libraryFixture(t)
	r := x.publish(1, 1, "WEB-DL", true)
	old := x.e.root
	if parser.Within(old, r.Source) || !parser.Within(old, r.Target) {
		t.Fatal("bad fixture")
	}
	if err := os.Rename(native(t, old), native(t, filepath.Join(t.TempDir(), "offline"))); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{Clear, Repair} {
		if _, err := x.e.PlanLibrary(ctx, x.db, LibraryRequest{Action: action, IDs: []int64{r.ID}}); !errors.Is(err, os.ErrNotExist) {
			t.Fatal(action, err)
		}
	}
	if _, _, err := x.e.MissingRecords(ctx, x.db); err == nil {
		t.Fatal("offline share treated as empty")
	}
	read(t, r.Source)
	if !x.record(r.ID).Undo {
		t.Fatal("lost receipt")
	}
}
