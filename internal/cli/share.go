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

package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/notify"
	"github.com/danilrwx/box/internal/share"
	"github.com/danilrwx/box/internal/ssh"
)

// there is the machine's folder as a side of the shared one: every question is
// a command over ssh.
type there struct {
	app     *App
	machine config.Machine
	home    string
	root    string // the folder, under the home there
}

// riding makes an ssh command line one that rides the connection already open
// to the machine, or does not run. Left to itself, an ssh that finds the shared
// connection full or gone quietly makes a new one, and a new one asks for the
// key: a look at the folder every few seconds would be a question every few
// seconds. With nothing to authenticate with, such a command fails at once and
// without a word, and the next round tries again.
func riding(argv []string) []string {
	if len(argv) == 0 || argv[0] != "ssh" {
		return argv
	}

	only := []string{
		"-o", "ControlMaster=no", "-o", "BatchMode=yes",
		"-o", "IdentityAgent=none", "-o", "IdentitiesOnly=yes", "-o", "IdentityFile=/dev/null",
		"-o", "PubkeyAuthentication=no", "-o", "PasswordAuthentication=no", "-o", "KbdInteractiveAuthentication=no",
	}

	return append(append([]string{"ssh"}, only...), argv[1:]...)
}

// List asks the machine for its files. A line that makes no sense is the
// machine's listing gone wrong, and no listing at all is better than half of
// one: files it left out would look removed.
func (t there) List() (map[string]share.Stat, error) {
	out, err := t.app.Output(riding(ssh.ShareList(t.machine, t.home, t.root)))
	if err != nil {
		return nil, err
	}

	files := map[string]share.Stat{}

	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}

		fields := strings.Split(line, "\t")
		if len(fields) != 3 {
			// A name with a tab or a line end in it: not ours to carry.
			continue
		}

		size, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("the machine listed %q", line)
		}

		files[fields[0]] = share.Stat{Size: size, Mod: fields[2]}
	}

	return files, nil
}

func (t there) Read(path string) ([]byte, error) {
	if !share.Valid(path) {
		return nil, fmt.Errorf("%q is not a path in the folder", path)
	}

	return t.app.Output(riding(ssh.ShareRead(t.machine, t.home, t.root+"/"+path)))
}

func (t there) Write(path string, data []byte) error {
	if !share.Valid(path) {
		return fmt.Errorf("%q is not a path in the folder", path)
	}

	return t.app.Push(riding(ssh.Write(t.machine, t.home, t.root+"/"+path)), data)
}

func (t there) Remove(path string) error {
	if !share.Valid(path) {
		return fmt.Errorf("%q is not a path in the folder", path)
	}

	_, err := t.app.Output(riding(ssh.ShareRemove(t.machine, t.home, t.root, path)))

	return err
}

// sharer is the target's shared folder: the one here, the one there, and what
// is worth a word said as a notification, the terminal being the session's.
func (a *App) sharer(machine config.Machine) *share.Pair {
	home := a.Getenv("HOME")

	pair := &share.Pair{
		Here:  share.Dir(filepath.Join(home, machine.Share.Here)),
		There: there{app: a, machine: machine, home: home, root: machine.Share.There},
		Name:  machine.Name,
	}

	if a.Show != nil {
		pair.Note = func(text string) {
			a.Show(machine.Name, notify.Notice{Urgency: "normal", App: "shared folder", Title: text})
		}
	}

	return pair
}

// shareLock makes this the one session that keeps the target's folder: two
// that compared the same folders would only get in each other's way. It
// returns nothing when another session of this computer has it already.
func shareLock(target string) (release func()) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return nil
	}

	dir = filepath.Join(dir, "box")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil
	}

	file, err := os.OpenFile(filepath.Join(dir, "share-"+target+".lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil
	}

	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = file.Close()

		return nil
	}

	return func() { _ = file.Close() }
}

// sharedConnection says whether commands to the machine ride a connection
// that is kept: box's own, or the one Lima keeps. Without one every look at
// the folder would be a new connection, and the folder is not kept at all.
func sharedConnection(machine config.Machine) bool {
	return machine.Multiplex || machine.Type == "lima"
}

// watchShare repeats the round until ctx ends. It is silent: the terminal
// belongs to the session by now, and the next round tries again anyway.
func watchShare(ctx context.Context, pair *share.Pair, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = pair.Round()
		}
	}
}
