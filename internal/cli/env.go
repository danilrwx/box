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
	"fmt"
	"strconv"
	"time"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/env"
	"github.com/danilrwx/box/internal/ssh"
)

// variables is the file of the machine's environment variables, to be held
// there for the session like a secret, in memory; box-env is put beside it to
// hand them to a program. A variable whose command fails is said so and left
// out; the rest still go.
func (a *App) variables(machine config.Machine) []byte {
	home := a.Getenv("HOME")
	vars := make([]env.Var, 0, len(machine.Env))

	for _, item := range machine.Env {
		value := []byte(item.Value)

		if item.Command != "" {
			printed, err := a.Secret(item.Command)
			if err != nil {
				fmt.Fprintf(a.Stderr, "box: env %s: %v\n", item.Name, err)

				continue
			}

			// A command ends its answer with a line feed that is not part of it.
			value = bytes.TrimSuffix(bytes.TrimSuffix(printed, []byte("\n")), []byte("\r"))
		}

		vars = append(vars, env.Var{Name: item.Name, Value: string(value)})
	}

	if _, err := a.Push(ssh.Riding(ssh.Install(machine, home, env.Wrapper)), []byte(env.Script)); err != nil {
		a.beside(machine, "env", err)
	}

	return env.Render(strconv.FormatInt(time.Now().UnixNano(), 36), vars)
}
