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

// Package share keeps a folder on this computer and one on the machine the
// same, both ways: what is put, changed or removed in one appears so in the
// other within a round. It is two ordinary folders and a comparison, not a
// mount: nothing is needed of the machine but a shell, so it works in a pod as
// on a server.
package share

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"unicode"
)

// Stat is what tells one state of a file from another without reading it.
type Stat struct {
	Size int64
	// Mod is when it was last written, as the side tells it. Only ever
	// compared with what the same side said before.
	Mod string
}

// Side is one of the two folders. Paths are relative, with slashes.
type Side interface {
	// List is every regular file in the folder.
	List() (map[string]Stat, error)
	Read(path string) ([]byte, error)
	// Write puts the file there whole, making the folders above it.
	Write(path string, data []byte) error
	Remove(path string) error
}

// DefaultLimit is the largest file that is carried: each is read whole.
const DefaultLimit = 256 << 20

// Pair is a folder here and one there, and what they were when last in step.
type Pair struct {
	Here, There Side
	// Name is the target's, for the copy the machine's version is kept under
	// when a file was changed on both sides.
	Name string
	// Limit is the largest file carried; DefaultLimit when zero.
	Limit int64
	// Note is told what is worth a word: a file too large, a file changed on
	// both sides. Each thing once.
	Note func(string)

	known map[string]both
	said  map[string]bool
}

// both is a file as each side had it when the two were the same.
type both struct{ here, there Stat }

// Valid says whether a path is one to carry: relative, inside the folder,
// without characters a listing could not hold, and not one of our own files
// in the making.
func Valid(path string) bool {
	if path == "" || len(path) > 1024 || strings.HasPrefix(path, "/") || strings.HasSuffix(path, ".box-new") {
		return false
	}

	if strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return false
	}

	for _, part := range strings.Split(path, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}

	return true
}

func (p *Pair) note(key, text string) {
	if p.said == nil {
		p.said = map[string]bool{}
	}

	if p.Note == nil || p.said[key] {
		return
	}

	p.said[key] = true
	p.Note(text)
}

// Round brings the two folders in step once. A side that cannot be listed
// ends the round before anything is touched: a folder that could not be read
// is not an empty one, and nothing is removed on its account.
func (p *Pair) Round() error {
	here, err := p.Here.List()
	if err != nil {
		return fmt.Errorf("this computer's folder: %w", err)
	}

	there, err := p.There.List()
	if err != nil {
		return fmt.Errorf("the machine's folder: %w", err)
	}

	if p.known == nil {
		p.known = map[string]both{}
	}

	limit := p.Limit
	if limit == 0 {
		limit = DefaultLimit
	}

	paths := map[string]bool{}
	for path := range here {
		paths[path] = true
	}

	for path := range there {
		paths[path] = true
	}

	for path := range p.known {
		paths[path] = true
	}

	order := make([]string, 0, len(paths))
	for path := range paths {
		order = append(order, path)
	}

	sort.Strings(order)

	// What was written where: its new state is asked for afterwards.
	var toHere, toThere []string

	var problems []error

	for _, path := range order {
		if !Valid(path) {
			continue
		}

		h, inHere := here[path]
		t, inThere := there[path]

		if h.Size > limit || t.Size > limit {
			p.note("large "+path, fmt.Sprintf("%s is larger than %d MiB and is not carried", path, limit>>20))

			continue
		}

		was, known := p.known[path]
		hereSame := known && inHere && h == was.here
		thereSame := known && inThere && t == was.there

		var err error

		switch {
		case hereSame && thereSame:
		case !inHere && !inThere:
			delete(p.known, path)
		case known && !inHere && thereSame:
			// Removed here, untouched there.
			if err = p.There.Remove(path); err == nil {
				delete(p.known, path)
			}
		case known && !inThere && hereSame:
			if err = p.Here.Remove(path); err == nil {
				delete(p.known, path)
			}
		case inHere && (!inThere || thereSame):
			// New or changed here, and the machine has nothing newer of its own.
			if err = copyFile(p.Here, p.There, path); err == nil {
				toThere = append(toThere, path)
			}
		case inThere && (!inHere || hereSame):
			if err = copyFile(p.There, p.Here, path); err == nil {
				toHere = append(toHere, path)
			}
		default:
			// On both sides and not as it was on either: never seen in step, or
			// changed on both since.
			var same bool

			if same, err = p.settle(path); err == nil && !same {
				toThere = append(toThere, path)
			}
		}

		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", path, err))

			continue
		}

		// As listed, for now; a side that was written is asked again below.
		if inHere && inThere {
			p.known[path] = both{here: h, there: t}
		}
	}

	if err := p.learn(toHere, toThere, here, there); err != nil {
		problems = append(problems, err)
	}

	return errors.Join(problems...)
}

// settle deals with a file that is on both sides and was not seen in step. If
// the two are the same there is nothing to do. If not, this computer's is the
// one that stays, and the machine's is kept beside it under the target's name:
// nothing anyone wrote is lost, and somebody who can read decides.
func (p *Pair) settle(path string) (same bool, err error) {
	mine, err := p.Here.Read(path)
	if err != nil {
		return false, err
	}

	theirs, err := p.There.Read(path)
	if err != nil {
		return false, err
	}

	if bytes.Equal(mine, theirs) {
		return true, nil
	}

	kept := path + ".from-" + p.Name
	if err := p.Here.Write(kept, theirs); err != nil {
		return false, err
	}

	p.note("both "+path, fmt.Sprintf("%s was changed here and on the machine; the machine's is kept as %s", path, kept))

	return false, p.There.Write(path, mine)
}

// learn records the files that were carried as in step: the side they came
// from as it was listed, the side they went to as it is now. A file that was
// changed again meanwhile differs from the record, and goes in the next round.
func (p *Pair) learn(toHere, toThere []string, here, there map[string]Stat) error {
	if len(toHere) > 0 {
		now, err := p.Here.List()
		if err != nil {
			return fmt.Errorf("this computer's folder: %w", err)
		}

		for _, path := range toHere {
			if stat, ok := now[path]; ok {
				p.known[path] = both{here: stat, there: there[path]}
			}
		}
	}

	if len(toThere) > 0 {
		now, err := p.There.List()
		if err != nil {
			return fmt.Errorf("the machine's folder: %w", err)
		}

		for _, path := range toThere {
			if stat, ok := now[path]; ok {
				p.known[path] = both{here: here[path], there: stat}
			}
		}
	}

	return nil
}

func copyFile(from, to Side, path string) error {
	data, err := from.Read(path)
	if err != nil {
		return err
	}

	return to.Write(path, data)
}

// Dir is a folder of this computer as a Side.
type Dir string

// List walks the folder. One that is not there yet is made: an empty folder
// is a folder.
func (d Dir) List() (map[string]Stat, error) {
	root, err := d.open()
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // close a read-only directory handle

	files := map[string]Stat{}

	err = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if !entry.Type().IsRegular() {
			return nil
		}

		info, err := entry.Info()
		if err != nil {
			// Removed while we walked: not there, then.
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}

			return err
		}

		if Valid(path) {
			files[path] = Stat{Size: info.Size(), Mod: strconv.FormatInt(info.ModTime().UnixNano(), 10)}
		}

		return nil
	})

	return files, err
}

func (d Dir) open() (*os.Root, error) {
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return nil, err
	}

	info, err := os.Lstat(string(d))
	if err != nil {
		return nil, err
	}

	if !info.IsDir() {
		return nil, fmt.Errorf("%q must be a directory", d)
	}

	root, err := os.OpenRoot(string(d))
	if err != nil {
		return nil, err
	}

	opened, err := root.Stat(".")
	if err != nil {
		_ = root.Close()

		return nil, err
	}

	if !os.SameFile(info, opened) {
		_ = root.Close()

		return nil, fmt.Errorf("the shared directory %q changed while opening", d)
	}

	return root, nil
}

func (d Dir) Read(rel string) ([]byte, error) {
	if !Valid(rel) {
		return nil, fmt.Errorf("%q is not a path in the folder", rel)
	}

	root, err := d.open()
	if err != nil {
		return nil, err
	}
	defer root.Close() //nolint:errcheck // close a read-only directory handle

	file, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close() //nolint:errcheck // close a read-only file

	info, err := file.Stat()
	if err != nil {
		return nil, err
	}

	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%q is not a regular file", rel)
	}

	data, err := io.ReadAll(io.LimitReader(file, DefaultLimit+1))
	if len(data) > DefaultLimit {
		return nil, fmt.Errorf("%q exceeds the shared file size limit", rel)
	}

	return data, err
}

// Write publishes a complete file inside the shared directory.
func (d Dir) Write(rel string, data []byte) error {
	if !Valid(rel) {
		return fmt.Errorf("%q is not a path in the folder", rel)
	}

	root, err := d.open()
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // close a directory handle

	parent := filepath.Dir(rel)
	if err := root.MkdirAll(parent, 0o700); err != nil {
		return err
	}

	tmp := filepath.Join(parent, rand.Text()+".box-new")

	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}

	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = root.Remove(tmp)
		return err
	}

	if err := root.Rename(tmp, rel); err != nil {
		_ = root.Remove(tmp)
		return err
	}

	return nil
}

// Remove takes the file away, and the folders it leaves empty.
func (d Dir) Remove(rel string) error {
	if !Valid(rel) {
		return fmt.Errorf("%q is not a path in the folder", rel)
	}

	root, err := d.open()
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // close a directory handle

	if err := root.Remove(rel); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	for dir := filepath.Dir(rel); dir != "." && root.Remove(dir) == nil; dir = filepath.Dir(dir) {
	}

	return nil
}
