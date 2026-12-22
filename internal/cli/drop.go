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
	"errors"
	"path/filepath"
	"strings"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/ssh"
)

// incoming is where a file dropped on the terminal goes on the machine when
// the target has no shared folder to put it in.
const incoming = ".box/incoming"

// dropper puts a file dropped on the terminal on the machine and answers the
// path it has there: in the target's shared folder, when there is one, or
// under the home in .box/incoming.
func (a *App) dropper(machine config.Machine) func(local string) (string, error) {
	home := a.Getenv("HOME")

	folder := incoming
	if machine.Share != nil {
		folder = machine.Share.There
	}

	return func(local string) (string, error) {
		content, err := a.ReadFile(local)
		if err != nil {
			return "", err
		}

		printed, err := a.Push(ssh.Riding(ssh.Drop(machine, home, folder, filepath.Base(local))), content)
		if err != nil {
			return "", err
		}

		path := strings.TrimSpace(string(printed))
		if path == "" {
			return "", errors.New("the machine did not say where the file went")
		}

		return path, nil
	}
}
