package rotatewriter

import (
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCalendarBoundaries(t *testing.T) {
	for _, tc := range []struct {
		layout, first, second string
		start                 time.Time
	}{
		{"YmdH", "2026112713", "2026112714", time.Date(2026, 11, 27, 13, 59, 58, 0, time.UTC)},
		{"Ymd", "20261127", "20261128", time.Date(2026, 11, 27, 23, 59, 58, 0, time.UTC)},
		{"Ym", "202612", "202701", time.Date(2026, 12, 31, 23, 59, 58, 0, time.UTC)},
		{"Y-m-d-H", "2026-11-27-13", "2026-11-27-14", time.Date(2026, 11, 27, 13, 59, 58, 0, time.UTC)},
	} {
		t.Run(tc.layout, func(t *testing.T) {
			dir := t.TempDir()
			now := tc.start
			w, err := newWriter(Config{Filename: filepath.Join(dir, "app-{"+tc.layout+"}.log")}, func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			defer checkClose(t, w)
			writeRecord(t, w, "first\n")
			now = now.Add(time.Second)
			writeRecord(t, w, "same period\n")
			now = now.Add(time.Second)
			writeRecord(t, w, "next period\n")
			now = tc.start // Clock rollback does not reopen an earlier period.
			writeRecord(t, w, "rollback\n")
			if err := w.Close(); err != nil {
				t.Fatal(err)
			}
			assertRecord(t, filepath.Join(dir, "app-"+tc.first+".log"), "first\nsame period\n")
			assertRecord(t, filepath.Join(dir, "app-"+tc.second+".log"), "next period\nrollback\n")
		})
	}
}

func TestCalendarCompressionRetentionAndSize(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)
	cfg := Config{Filename: filepath.Join(dir, "app-{YmdH}.log"), MaxSize: 5, MaxBackups: 2, MaxAge: 1, Compress: true}
	w, err := newWriter(cfg, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, w)
	for _, name := range []string{"app-2026112001.log", "app-2026112710.log", "app-2026112710.log.note", "app-2026113110.log", "app-2026112717.log"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeRecord(t, w, "11111")
	writeRecord(t, w, "22222") // size backup within this period
	now = now.Add(2 * time.Hour)
	writeRecord(t, w, "33333") // jump across an empty period
	files, err := w.backups()
	if err != nil || len(files) != 2 {
		t.Fatalf("unexpected backups %v: %v", files, err)
	}
	for i, want := range []string{"22222", "11111"} {
		if !files[i].compressed {
			t.Fatal("retained backup was not compressed", files[i])
		}
		assertRecord(t, files[i].path, want)
	}
	assertRecord(t, filepath.Join(dir, "app-2026112715.log"), "33333")
	for _, name := range []string{"app-2026112710.log.note", "app-2026113110.log", "app-2026112717.log"} {
		assertRecord(t, filepath.Join(dir, name), "original")
	}
	for _, name := range []string{"app-2026112001.log", "app-2026112710.log", "app-2026112710.log.gz", "app-2026112713.log", "app-2026112714.log"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected file %s: %v", name, err)
		}
	}
}

func TestCalendarOpenFailureRecoveryAndOwnership(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 27, 13, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	cfg := Config{Filename: filepath.Join(dir, "app-{YmdH}.log"), Compress: true}
	w, err := newWriter(cfg, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, w)
	if _, err := newWriter(cfg, clock); !errors.Is(err, ErrOwned) {
		t.Fatal("second owner of calendar series", err)
	}
	first := filepath.Join(dir, "app-2026112713.log")
	next := filepath.Join(dir, "app-2026112714.log")
	other := newTestWriter(t, Config{Filename: next, MaxSize: 1024})
	writeRecord(t, other, "existing\n")
	writeRecord(t, w, "first\n")
	now = now.Add(time.Hour)
	writeRecord(t, w, "retry later\n")
	if err := w.MaintenanceError(); !errors.Is(err, ErrOwned) {
		t.Fatal("missed new-period ownership error", err)
	}
	assertRecord(t, first, "first\nretry later\n")
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	writeRecord(t, w, "new period\n")
	assertRecord(t, first+".gz", "first\nretry later\n")
	assertRecord(t, next, "existing\nnew period\n")
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := newWriter(cfg, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, restarted)
	writeRecord(t, restarted, "restart\n")
	assertRecord(t, next, "existing\nnew period\nrestart\n")
}

func TestCalendarMaintenanceOnFirstWriteAfterRestart(t *testing.T) {
	dir := t.TempDir()
	cfg := Config{Filename: filepath.Join(dir, "app-{Ymd}.log"), MaxBackups: 2, MaxAge: 1, Compress: true}
	for _, tc := range []struct {
		day int
		log string
	}{{24, "expired"}, {26, "last period"}, {27, "current period"}} {
		now := time.Date(2026, 11, tc.day, 12, 0, 0, 0, time.UTC)
		w, err := newWriter(cfg, func() time.Time { return now })
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = w.Close() })
		writeRecord(t, w, tc.log)
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
	}
	assertRecord(t, filepath.Join(dir, "app-20261126.log.gz"), "last period")
	assertRecord(t, filepath.Join(dir, "app-20261127.log"), "current period")
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatalf("want only the active file and one compressed backup, got %v (%v)", entries, err)
	}
}

func TestCalendarRetentionDoesNotCountAnotherWritersActiveFile(t *testing.T) {
	for _, alias := range []bool{false, true} {
		name := "direct ownership"
		if alias {
			name = "hard link"
		}
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			archive := filepath.Join(dir, "app-20261125.log")
			if err := os.WriteFile(archive, []byte("archive\n"), 0600); err != nil {
				t.Fatal(err)
			}
			active := filepath.Join(dir, "app-20261126.log")
			path := active
			if alias {
				path = filepath.Join(dir, "other.log")
			}
			other := newTestWriter(t, Config{Filename: path})
			writeRecord(t, other, "other\n")
			if alias {
				if err := os.Link(path, active); err != nil {
					t.Skipf("hard links unavailable: %v", err)
				}
			}
			w, err := newWriter(Config{Filename: filepath.Join(dir, "app-{Ymd}.log"), MaxBackups: 1}, func() time.Time {
				return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)
			})
			if err != nil {
				t.Fatal(err)
			}
			defer checkClose(t, w)
			writeRecord(t, w, "current\n")
			assertRecord(t, active, "other\n")
			assertRecord(t, archive, "archive\n")
		})
	}
}

func TestCalendarRetainsNewestLogAcrossRepeatedHour(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	previous := time.Local
	time.Local = loc
	t.Cleanup(func() { time.Local = previous })
	now := time.Date(2026, 11, 1, 5, 30, 0, 0, time.UTC) // First 01:30.
	dir := t.TempDir()
	w, err := newWriter(Config{Filename: filepath.Join(dir, "app-{YmdH}.log"), LocalTime: true, MaxSize: 5, MaxBackups: 1}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, w)
	writeRecord(t, w, "early")
	now = now.Add(time.Hour) // Second 01:30. The first record becomes a shard.
	writeRecord(t, w, "later")
	now = now.Add(30 * time.Minute)
	writeRecord(t, w, "after")
	assertRecord(t, filepath.Join(dir, "app-2026110101.log"), "later")
	files, err := w.backups()
	if err != nil || len(files) != 1 || !files[0].stamp.Equal(now) {
		t.Fatalf("want one backup with period end %v, got %v (%v)", now, files, err)
	}
}

func TestLocalPeriodEnd(t *testing.T) {
	for _, tc := range []struct{ zone, period, want string }{
		{"America/New_York", "2026030801", "2026-03-08T07:00:00Z"},
		{"Australia/Lord_Howe", "2026040501", "2026-04-04T15:30:00Z"},
		{"America/New_York", "2040123123", "2041-01-01T05:00:00Z"},
	} {
		t.Run(tc.zone+"/"+tc.period, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			name := periodName{layout: "2006010215"}
			if got := name.end(tc.period, loc).UTC().Format(time.RFC3339); got != tc.want {
				t.Fatalf("end = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestValidateFilename(t *testing.T) {
	for _, path := range []string{"a-{Y}.log", "a-{YmdHi}.log", "{Ymd}/app.log", "a-{Ymd}-{YmdH}.log", "app-{Ymd.log", "app-Ymd}.log"} {
		if _, err := ValidateFilename(path); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	for _, path := range []string{"fixed.log", "app-{Ym}.log", "app-{Ymd}.log", "app-{YmdH}.log", "{Y-m}", "{Y-m-d}", "{Y-m-d-H}"} {
		if _, err := ValidateFilename(path); err != nil {
			t.Fatalf("rejected %s: %v", path, err)
		}
	}
}

func writeRecord(t *testing.T, w *Writer, text string) {
	t.Helper()
	if n, err := w.Write([]byte(text)); err != nil || n != len(text) {
		t.Fatalf("append %d/%d bytes: %v", n, len(text), err)
	}
}

func assertRecord(t *testing.T, path, want string) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer checkClose(t, f)
	var reader io.Reader = f
	if filepath.Ext(path) == ".gz" {
		gz, err := gzip.NewReader(f)
		if err != nil {
			t.Fatal(err)
		}
		defer checkClose(t, gz)
		reader = gz
	}
	data, err := io.ReadAll(reader)
	if err != nil || string(data) != want {
		t.Fatalf("read %s: got %q, want %q: %v", path, data, want, err)
	}
}
