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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/ssh"
)

// syncer keeps the target's sync files on the machine equal to the ones here.
type syncer struct {
	app     *App
	machine config.Machine
	home    string
	sent    map[string][]byte // what the machine has, by its path there
}

func (a *App) syncer(machine config.Machine) *syncer {
	return &syncer{app: a, machine: machine, home: a.Getenv("HOME"), sent: map[string][]byte{}}
}

// once sends every file that differs from what was sent last. A file that is
// not here (a certificate not signed yet) is not an error: it is sent when it
// appears.
func (s *syncer) once() error {
	var problems []error

	for _, file := range s.machine.Sync {
		content, err := s.app.ReadFile(filepath.Join(s.home, file.Here))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err == nil {
			if last, ok := s.sent[file.There]; ok && bytes.Equal(last, content) {
				continue
			}

			_, err = s.app.Push(ssh.Riding(ssh.Write(s.machine, s.home, file.There)), content)
		}

		if err != nil {
			problems = append(problems, fmt.Errorf("sync ~/%s: %w", file.Here, err))

			continue
		}

		s.sent[file.There] = content
	}

	return errors.Join(problems...)
}

// watch repeats once until ctx ends. It is silent: the terminal belongs to the
// session by now, and the next round tries again anyway.
func (s *syncer) watch(ctx context.Context, every time.Duration) {
	patiently(ctx, every, s.once)
}

// patiently repeats round every so often until ctx ends. A round that failed
// is tried again later and later, up to a minute apart: a connection with no
// room for the command will have none three seconds on either, and asking is
// not free. One that worked brings the pace back.
func patiently(ctx context.Context, every time.Duration, round func() error) {
	wait := every

	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}

		if round() == nil {
			wait = every
		} else if wait = 2 * wait; wait > 20*every {
			wait = 20 * every
		}
	}
}
