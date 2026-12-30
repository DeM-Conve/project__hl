package rotation

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/DeM-Conve/project__hl/internal/fsutil"
)

// put writes an archive; rows "" leaves user_rows out. size pads it with data that doesn't
// compress. Archives are written in the order the tests list them, one minute apart.
func put(t *testing.T, dir, name, rows string, size int) string {
	t.Helper()
	info := "format=1\napp=notes\n"
	if rows != "" {
		info += "user_rows=" + rows + "\n"
	}
	return putInfo(t, dir, name, info, size)
}

var written = time.Now().Add(-24 * time.Hour)

func putInfo(t *testing.T, dir, name, info string, size int) string {
	t.Helper()
	pad := make([]byte, size)
	rand.New(rand.NewSource(1)).Read(pad)
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, f := range []struct {
		name string
		data []byte
	}{{"backup-info.txt", []byte(info)}, {"db.sql", pad}} {
		if err := tw.WriteHeader(&tar.Header{Name: f.name, Mode: 0o600, Size: int64(len(f.data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close(), os.WriteFile(filepath.Join(dir, name), b.Bytes(), 0o600)); err != nil {
		t.Fatal(err)
	}
	written = written.Add(time.Minute)
	if err := os.Chtimes(filepath.Join(dir, name), written, written); err != nil {
		t.Fatal(err)
	}
	return name
}

func at(day int) string { return fmt.Sprintf("notes-202612%02d-030000.tar.gz", day) }

func folder(t *testing.T, keep int) Folder {
	return Folder{App: "notes", Dir: t.TempDir(), Keep: keep, Lock: filepath.Join(t.TempDir(), "notes")}
}

func left(t *testing.T, f Folder) string {
	t.Helper()
	entries, err := os.ReadDir(f.Dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if e.Name() != ".backup.lock" {
			names = append(names, e.Name())
		}
	}
	return strings.Join(names, " ")
}

func check(t *testing.T, f Folder, want ...string) {
	t.Helper()
	sort.Strings(want)
	if got := left(t, f); got != strings.Join(want, " ") {
		t.Errorf("left\n  %s\nwant\n  %s", got, strings.Join(want, " "))
	}
}

func rotate(t *testing.T, f Folder, protect ...string) Result {
	t.Helper()
	res, err := f.Rotate(context.Background(), protect...)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestKeepsFullestAndNewest(t *testing.T) {
	const big = 4000
	for _, c := range []struct {
		name string
		keep int
		rows []string // day 1, 2, ...
		size []int
		want []int
	}{
		{"growing: the 3 newest", 3, []string{"1", "2", "3", "4", "5"}, nil, []int{3, 4, 5}},
		{"after a data loss", 3, []string{"1", "90", "0", "0", "1", "2"}, nil, []int{2, 5, 6}},
		{"the fullest is the second newest", 3, []string{"1", "2", "9", "3"}, nil, []int{2, 3, 4}},
		{"keep 2 keeps the fullest", 2, []string{"9", "1", "1", "1"}, nil, []int{1, 4}},
		{"keep 5", 5, []string{"9", "1", "1", "1", "1", "1", "1"}, nil, []int{1, 4, 5, 6, 7}},
		{"few enough", 3, []string{"9", "1", "1"}, nil, []int{1, 2, 3}},
		{"one user before and after the loss: the bigger file", 3, []string{"1", "1", "1", "1", "1"}, []int{0, big, 0, 0, 0}, []int{2, 4, 5}},
		{"unknown counts as data", 3, []string{"", "0", "0", "0", "0"}, nil, []int{1, 4, 5}},
		{"a big unknown over a few rows", 3, []string{"", "0", "1", "1", "1"}, []int{big, 0, 0, 0, 0}, []int{1, 4, 5}},
		{"rows over a small unknown", 3, []string{"", "50", "0", "0", "0"}, []int{0, big, 0, 0, 0}, []int{2, 4, 5}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := folder(t, c.keep)
			for i, r := range c.rows {
				size := 0
				if c.size != nil {
					size = c.size[i]
				}
				put(t, f.Dir, at(i+1), r, size)
			}
			rotate(t, f)
			var want []string
			for _, d := range c.want {
				want = append(want, at(d))
			}
			check(t, f, want...)
			// Nothing more goes the second time.
			if res := rotate(t, f); len(res.Deleted) > 0 {
				t.Errorf("deleted more: %v", res.Deleted)
			}
		})
	}
}

// Every kind counts alike, and a tag protects nothing.
func TestAllKindsCount(t *testing.T) {
	f := folder(t, 3)
	put(t, f.Dir, "notes-before-upgrade-20261201-030000.tar.gz", "1", 0)
	put(t, f.Dir, "notes-pre-restore-20261202-030000.tar.gz", "1", 0)
	put(t, f.Dir, at(3), "7", 0)
	put(t, f.Dir, at(4), "7", 0)
	put(t, f.Dir, "notes-pre-restore-20261205-030000.tar.gz", "7", 0)
	rotate(t, f)
	check(t, f, at(3), at(4), "notes-pre-restore-20261205-030000.tar.gz")
}

// Names dated in the future (the clock or the time zone changed) take the newest places; neither
// the fullest archive nor the one just written goes for them.
func TestFutureDatedNames(t *testing.T) {
	for _, keep := range []int{2, 3} {
		f := folder(t, keep)
		full := put(t, f.Dir, at(1), "90", 0)
		for d := 25; d <= 28; d++ {
			put(t, f.Dir, at(d), "1", 0)
		}
		made := put(t, f.Dir, at(5), "1", 0)
		rotate(t, f)
		want := []string{full, made, at(28)}
		if keep == 3 {
			want = append(want, at(27))
		}
		check(t, f, want...)
	}
}

// The restored and the safety archive stay on top of the limit, and don't cost the fullest one
// its place; a name may come as ./name.
func TestProtected(t *testing.T) {
	f := folder(t, 2)
	restored := put(t, f.Dir, at(1), "2", 0)
	full := put(t, f.Dir, at(2), "90", 0)
	for d := 3; d <= 6; d++ {
		put(t, f.Dir, at(d), "1", 0)
	}
	safety := put(t, f.Dir, "notes-pre-restore-20261207-030000.tar.gz", "1", 0)
	rotate(t, f, "./"+restored, safety)
	check(t, f, restored, full, safety)
}

// Files that aren't this app's archives are never deleted; damaged and unreadable ones aren't
// either, and never count as the fullest or the newest.
func TestLeavesTheRestAlone(t *testing.T) {
	f := folder(t, 3)
	cut := put(t, f.Dir, at(20), "99999", 4000) // its manifest can still be read
	b, err := os.ReadFile(filepath.Join(f.Dir, cut))
	if err != nil {
		t.Fatal(err)
	}
	flipped := at(21)
	bad := bytes.Clone(b)
	bad[len(bad)-6] ^= 0xff // in gzip's checksum
	locked := put(t, f.Dir, at(22), "99999", 0)
	photos := "photos-20200101-000000.tar.gz"
	others := map[string][]byte{
		cut: b[:len(b)-200], flipped: bad, photos: []byte("not an archive of hl's"),
		"notes-20261230-030000.tar.gz.partial": b, "notes-20261230-030000.sql.gz": b, "notes.tar.gz": b, "README": []byte("x"),
	}
	want := []string{locked}
	for n, data := range others {
		if err := os.WriteFile(filepath.Join(f.Dir, n), data, 0o600); err != nil {
			t.Fatal(err)
		}
		want = append(want, n)
	}
	if err := os.Mkdir(filepath.Join(f.Dir, at(23)), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := put(t, t.TempDir(), at(24), "1", 0)
	if err := os.Symlink(outside, filepath.Join(f.Dir, at(24))); err != nil {
		t.Fatal(err)
	}
	other := putInfo(t, f.Dir, "blog-20200101-000000.tar.gz", "format=1\napp=notes\n", 0) // another app's name on it
	want = append(want, at(23), at(24), other)
	if err := os.Chmod(filepath.Join(f.Dir, locked), 0); err != nil {
		t.Fatal(err)
	}
	unusable := 5
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	for d := 1; d <= 5; d++ {
		put(t, f.Dir, at(d), fmt.Sprint(10-d), 0)
	}
	res := rotate(t, f)
	check(t, f, append(want, at(1), at(4), at(5))...)
	if len(res.Unusable) != unusable {
		t.Errorf("unusable: %v", res.Unusable)
	}
}

// In a folder several apps share, only the archives of this one go, also when another's name
// starts with it.
func TestSharedFolder(t *testing.T) {
	f := folder(t, 2)
	f.Slug = "notes"
	var want []string
	for d := 1; d <= 4; d++ {
		put(t, f.Dir, at(d), "1", 0)
		want = append(want, putInfo(t, f.Dir, fmt.Sprintf("notes-two-202612%02d-030000.tar.gz", d), "app=notes-two\n", 0))
	}
	rotate(t, f)
	check(t, f, append(want, at(3), at(4))...)
}

func TestKeepTooSmall(t *testing.T) {
	f := folder(t, 0)
	for d := 1; d <= 4; d++ {
		put(t, f.Dir, at(d), "1", 0)
	}
	if _, err := f.Rotate(context.Background()); err == nil {
		t.Error("no error for keep 0")
	}
	check(t, f, at(1), at(2), at(3), at(4))
}

// While the app's backup command or hl restore holds its lock, nothing is deleted.
func TestBusy(t *testing.T) {
	f := folder(t, 3)
	for d := 1; d <= 5; d++ {
		put(t, f.Dir, at(d), "1", 0)
	}
	for _, l := range []string{f.Lock, filepath.Join(f.Dir, ".backup.lock")} {
		unlock, err := fsutil.Lock(context.Background(), l)
		if err != nil {
			t.Fatal(err)
		}
		if res, err := f.Rotate(context.Background()); !errors.Is(err, ErrBusy) || len(res.Deleted) > 0 {
			t.Errorf("%s held: %v %v", l, res, err)
		}
		unlock()
	}
	rotate(t, f)
	check(t, f, at(3), at(4), at(5))
}

// Watch rotates at the start and again when an archive appears, and says a problem once.
func TestWatch(t *testing.T) {
	f := folder(t, 2)
	for d := 1; d <= 3; d++ {
		put(t, f.Dir, at(d), "1", 0)
	}
	if err := os.WriteFile(filepath.Join(f.Dir, at(9)), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := Folder{App: "gone", Dir: filepath.Join(f.Dir, "gone"), Keep: 2, Lock: f.Lock + "2"}
	var mu sync.Mutex
	log := ""
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		Watch(ctx, []Folder{gone, f}, 5*time.Millisecond, func(format string, a ...any) {
			mu.Lock()
			defer mu.Unlock()
			log += fmt.Sprintf(format, a...) + "\n"
		})
	}()
	wait := func(name string) {
		t.Helper()
		for i := 0; i < 1000; i++ {
			if _, err := os.Stat(filepath.Join(f.Dir, name)); errors.Is(err, os.ErrNotExist) {
				return
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Errorf("%s wasn't deleted", name)
	}
	wait(at(1))
	put(t, f.Dir, at(4), "1", 0)
	wait(at(2))
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	check(t, f, at(3), at(4), at(9))
	mu.Lock()
	defer mu.Unlock()
	if strings.Count(log, "left alone") != 1 || strings.Count(log, "gone: open") != 1 || !strings.Contains(log, "notes: deleted "+at(1)+" (keeping 2)") {
		t.Errorf("log:\n%s", log)
	}
}
