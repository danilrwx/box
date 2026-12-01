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

// Package cli is the command surface of box.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"runtime"
	"text/tabwriter"
	"time"

	"github.com/danilrwx/box/internal/clipboard"
	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/osc"
	"github.com/danilrwx/box/internal/ssh"
	"github.com/danilrwx/box/internal/term"
	"github.com/danilrwx/box/internal/version"
)

const usage = `box leads to the machine you work on.

  box                   the session on the default target
  box TARGET            the session on that target, or on any host ssh knows
  box TARGET SESSION    another tmux session there
  box ls                the configured targets
  box up TARGET         bring the machine up
  box down TARGET       stop it
  box version

Targets live in %s.
`

// App is box with its edges to the world exposed, so tests can stand in for
// them.
type App struct {
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	LookPath       func(string) (string, error)
	GOOS           string

	// Attach runs ssh with argv on the terminal and returns its exit code. Every
	// clipboard request in its output goes to onCopy.
	Attach func(argv []string, onCopy func(text []byte) bool) (int, error)
	// Local runs a shell line on this computer.
	Local func(line string) error
}

// Main runs box for the real world and returns the exit code.
func Main() int {
	app := &App{
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
		GOOS:     runtime.GOOS,
		Attach:   attach,
		Local:    local,
	}

	return app.Run(os.Args[1:])
}

// Run executes one command line.
func (a *App) Run(args []string) int {
	code, err := a.run(args)
	if err != nil {
		fmt.Fprintf(a.Stderr, "box: %v\n", err)

		return 1
	}

	return code
}

func (a *App) run(args []string) (int, error) {
	path, err := config.Path(a.Getenv)
	if err != nil {
		return 0, err
	}

	var command string
	if len(args) > 0 {
		command = args[0]
	}

	switch command {
	case "help", "-h", "--help":
		fmt.Fprintf(a.Stdout, usage, path)

		return 0, nil
	case "version", "--version":
		fmt.Fprintln(a.Stdout, "box", version.Version)

		return 0, nil
	}

	file, err := load(path)
	if err != nil {
		return 0, fmt.Errorf("%s: %w", path, err)
	}

	switch command {
	case "ls", "list":
		return 0, a.list(file, args[1:])
	case "up", "down":
		return 0, a.power(file, command, args[1:])
	default:
		return a.session(file, path, args)
	}
}

// load treats a missing file as an empty one: box works before it is configured.
func load(path string) (*config.File, error) {
	file, err := config.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return config.Parse("")
	}

	return file, err
}

func (a *App) list(file *config.File, args []string) error {
	if len(args) > 0 {
		return errors.New("ls takes no arguments")
	}

	fallback, _ := file.DefaultName()

	table := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "  TARGET\tPRESET\tSSH")

	for _, name := range file.Names() {
		machine, err := file.Machine(name)
		if err != nil {
			return err
		}

		mark := " "
		if name == fallback {
			mark = "*"
		}

		fmt.Fprintf(table, "%s %s\t%s\t%s\n", mark, name, machine.Preset, machine.Destination)
	}

	return table.Flush()
}

func (a *App) power(file *config.File, command string, args []string) error {
	if len(args) != 1 {
		return fmt.Errorf("usage: box %s TARGET", command)
	}

	machine, err := file.Machine(args[0])
	if err != nil {
		return err
	}

	line := machine.Start
	if command == "down" {
		line = machine.Stop
	}

	if line == "" {
		return fmt.Errorf("target %q has nothing to run for %q: set start and stop", machine.Name, command)
	}

	return a.Local(line)
}

func (a *App) session(file *config.File, path string, args []string) (int, error) {
	if len(args) > 2 {
		return 0, errors.New("usage: box [TARGET [SESSION]]")
	}

	var name string

	if len(args) > 0 {
		name = args[0]
	} else {
		var err error
		if name, err = file.DefaultName(); err != nil {
			return 0, fmt.Errorf("%w\n\nTry \"box HOST\" with a host from ~/.ssh/config, or describe targets in %s", err, path)
		}
	}

	machine, err := file.Machine(name)
	if err != nil {
		return 0, err
	}

	session := machine.Session

	if len(args) == 2 {
		if session == "" {
			return 0, fmt.Errorf("target %q has tmux = false: there are no sessions to name", name)
		}

		if session = args[1]; !config.ValidSession(session) {
			return 0, fmt.Errorf("session %q: letters, digits, - and _", session)
		}
	}

	if machine.Start != "" {
		if err := a.Local(machine.Start); err != nil {
			return 0, fmt.Errorf("bringing %q up: %w", name, err)
		}
	}

	return a.Attach(ssh.Attach(machine, a.Getenv("HOME"), session), a.copier())
}

// copier puts what the machine copies on this computer's clipboard. Without a
// clipboard here it declines, and the request goes on to the terminal.
func (a *App) copier() func([]byte) bool {
	argv := clipboard.Command(a.GOOS, a.Getenv, a.LookPath)
	if argv == nil {
		return func([]byte) bool { return false }
	}

	return func(text []byte) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		return clipboard.Write(ctx, argv, text) == nil
	}
}

func attach(argv []string, onCopy func([]byte) bool) (int, error) {
	var filter *osc.Filter

	code, err := term.Run(exec.Command("ssh", argv...), os.Stdin, os.Stdout, func(w io.Writer) io.Writer {
		filter = osc.NewFilter(w, onCopy)

		return filter
	})

	if filter != nil {
		_ = filter.Flush()
	}

	return code, err
}

func local(line string) error {
	cmd := exec.Command("sh", "-c", line)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stderr, os.Stderr

	return cmd.Run()
}
