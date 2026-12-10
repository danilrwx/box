// Copyright 2026 Daniil Antoshin
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package share_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/danilrwx/box/internal/share"
)

// folders are the two sides, each a directory here, and the pair between them.
type folders struct {
	t           *testing.T
	here, there string
	pair        *share.Pair
	notes       []string
	clock       time.Time
}

func newFolders(t *testing.T) *folders {
	t.Helper()

	f := &folders{t: t, here: t.TempDir(), there: t.TempDir(), clock: time.Now().Add(-time.Hour)}
	f.pair = &share.Pair{Here: share.Dir(f.here), There: share.Dir(f.there), Name: "vm", Note: func(text string) { f.notes = append(f.notes, text) }}

	return f
}

// put writes a file on a side, at a moment of its own: two writes within one
// tick of the clock would look like one.
func (f *folders) put(dir, name, text string) {
	f.t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}

	f.clock = f.clock.Add(time.Second)
	if err := os.Chtimes(path, f.clock, f.clock); err != nil {
		f.t.Fatal(err)
	}
}

func (f *folders) round() {
	f.t.Helper()

	if err := f.pair.Round(); err != nil {
		f.t.Fatal(err)
	}
}

// files is what a side holds: name to text.
func (f *folders) files(dir string) map[string]string {
	f.t.Helper()

	found := map[string]string{}

	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}

		text, err := os.ReadFile(path)
		rel, _ := filepath.Rel(dir, path)
		found[filepath.ToSlash(rel)] = string(text)

		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}

	return found
}

func (f *folders) same(want map[string]string) {
	f.t.Helper()

	if here, there := f.files(f.here), f.files(f.there); !reflect.DeepEqual(here, want) || !reflect.DeepEqual(there, want) {
		f.t.Fatalf("here %v\nthere %v\n want %v", here, there, want)
	}
}

func TestWhatIsPutOnOneSideAppearsOnTheOther(t *testing.T) {
	f := newFolders(t)

	f.put(f.here, "notes.txt", "from here")
	f.put(f.there, "logs/build.log", "from there")
	f.round()
	f.same(map[string]string{"notes.txt": "from here", "logs/build.log": "from there"})

	// Changed on either side, and the change goes over; nothing else is touched.
	f.put(f.there, "notes.txt", "mended there")
	f.put(f.here, "logs/build.log", "mended here")
	f.round()
	f.same(map[string]string{"notes.txt": "mended there", "logs/build.log": "mended here"})

	// A round with nothing to do does nothing, however often.
	before, _ := os.Stat(filepath.Join(f.there, "notes.txt"))

	f.round()
	f.round()

	if after, _ := os.Stat(filepath.Join(f.there, "notes.txt")); !after.ModTime().Equal(before.ModTime()) {
		t.Error("a file in step was written again")
	}
}

func TestWhatIsRemovedOnOneSideGoesFromTheOther(t *testing.T) {
	f := newFolders(t)

	f.put(f.here, "a.txt", "a")
	f.put(f.here, "deep/down/b.txt", "b")
	f.put(f.there, "c.txt", "c")
	f.round()

	if err := os.Remove(filepath.Join(f.here, "a.txt")); err != nil {
		t.Fatal(err)
	}

	if err := os.Remove(filepath.Join(f.there, "deep/down/b.txt")); err != nil {
		t.Fatal(err)
	}

	f.round()
	f.same(map[string]string{"c.txt": "c"})

	// And the folders it left empty with it.
	if _, err := os.Stat(filepath.Join(f.here, "deep")); err == nil {
		t.Error("an empty folder was left behind")
	}

	// Removed on one side and changed on the other: the change is what stays.
	f.put(f.here, "c.txt", "still wanted")

	if err := os.Remove(filepath.Join(f.there, "c.txt")); err != nil {
		t.Fatal(err)
	}

	f.round()
	f.same(map[string]string{"c.txt": "still wanted"})
}

func TestAFileChangedOnBothSidesLosesNothing(t *testing.T) {
	f := newFolders(t)

	f.put(f.here, "plan.txt", "one")
	f.round()

	f.put(f.here, "plan.txt", "mine")
	f.put(f.there, "plan.txt", "theirs")
	f.round()
	f.round()
	f.same(map[string]string{"plan.txt": "mine", "plan.txt.from-vm": "theirs"})

	if len(f.notes) != 1 || !strings.Contains(f.notes[0], "plan.txt.from-vm") {
		t.Errorf("said %q", f.notes)
	}

	// Two folders that meet for the first time with the same file: nothing to settle.
	g := newFolders(t)

	g.put(g.here, "same.txt", "equal")
	g.put(g.there, "same.txt", "equal")
	g.put(g.here, "other.txt", "mine")
	g.put(g.there, "other.txt", "theirs")
	g.round()
	g.round()
	g.same(map[string]string{"same.txt": "equal", "other.txt": "mine", "other.txt.from-vm": "theirs"})
}

// broken is a side that cannot be listed.
type broken struct{ share.Side }

func (broken) List() (map[string]share.Stat, error) { return nil, errors.New("no connection") }

func TestASideThatCannotBeReadCostsNothing(t *testing.T) {
	f := newFolders(t)

	f.put(f.here, "a.txt", "a")
	f.put(f.there, "b.txt", "b")
	f.round()

	// The machine is away: its folder is not empty, it is unknown.
	whole := f.pair.There
	f.pair.There = broken{whole}

	if err := f.pair.Round(); err == nil {
		t.Fatal("a round without the machine said nothing")
	}

	f.pair.There = whole
	f.round()
	f.same(map[string]string{"a.txt": "a", "b.txt": "b"})
}

func TestWhatIsTooLargeOrOddlyNamedStaysWhereItIs(t *testing.T) {
	f := newFolders(t)
	f.pair.Limit = 8

	f.put(f.here, "small.txt", "ok")
	f.put(f.here, "large.bin", "more than eight bytes")
	f.put(f.there, "half.txt.box-new", "being written")
	f.round()
	f.round()

	if got := f.files(f.there); !reflect.DeepEqual(got, map[string]string{"small.txt": "ok", "half.txt.box-new": "being written"}) {
		t.Errorf("there: %v", got)
	}

	if got := f.files(f.here); len(got) != 2 {
		t.Errorf("here: %v", got)
	}

	if len(f.notes) != 1 || !strings.Contains(f.notes[0], "large.bin") {
		t.Errorf("said %q", f.notes)
	}

	for _, path := range []string{"", "/etc/passwd", "../up", "a/../b", "a//b", "tab\there", "x.box-new"} {
		if share.Valid(path) {
			t.Errorf("%q is taken for a path in the folder", path)
		}
	}

	for _, path := range []string{"a", "a/b.txt", "имя файла.txt", ".hidden"} {
		if !share.Valid(path) {
			t.Errorf("%q is refused", path)
		}
	}

	// And a side is not written outside itself, whatever it is asked.
	side := share.Dir(f.here)
	if err := side.Write("../escaped", []byte("x")); err == nil {
		t.Error("written outside the folder")
	}

	names := []string{}
	for name := range f.files(filepath.Dir(f.here)) {
		names = append(names, name)
	}

	sort.Strings(names)

	for _, name := range names {
		if strings.HasSuffix(name, "escaped") {
			t.Errorf("found %s", name)
		}
	}
}

func TestShareOperationsKeepTheirDirectoryBoundary(t *testing.T) {
	folder := share.Dir(t.TempDir())

	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(string(folder), "linked")); err != nil {
		t.Fatal(err)
	}

	if err := folder.Write("regular/report.txt", []byte("report")); err != nil {
		t.Fatal(err)
	}

	if got, err := folder.Read("regular/report.txt"); err != nil || string(got) != "report" {
		t.Fatalf("read returned %q, %v", got, err)
	}

	if err := folder.Write("linked/report.txt", nil); err == nil {
		t.Fatal("accepted a path that resolves outside the share")
	}

	if _, err := folder.Read("linked/report.txt"); err == nil {
		t.Fatal("read accepted a path that resolves outside the share")
	}

	if err := folder.Remove("linked/report.txt"); err == nil {
		t.Fatal("remove accepted a path that resolves outside the share")
	}
}
