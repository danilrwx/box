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

//go:build unix

// Package term runs a command behind a pseudo-terminal of our own, so that box
// can read what the command prints before the real terminal does.
package term

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"syscall"

	"github.com/creack/pty"
	"golang.org/x/term"
)

// Run runs cmd to its end and returns its exit code.
//
// When in is a terminal the command gets a pseudo-terminal of the same size,
// its output passes through filter and its input through input; a nil input
// sends the keyboard to the command as it is. With piped input, only output
// sent to a terminal is filtered.
func Run(cmd *exec.Cmd, in *os.File, out io.Writer, filter, input func(io.Writer) io.Writer) (int, error) {
	stdin := int(in.Fd())

	if !term.IsTerminal(stdin) {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, out, os.Stderr
		if file, ok := out.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
			cmd.Stdout = filter(out)
		}

		if term.IsTerminal(int(os.Stderr.Fd())) {
			cmd.Stderr = filter(os.Stderr)
		}

		return exitCode(cmd.Run())
	}

	// The size is set before the command starts: its first line is already drawn
	// for the right window.
	size, err := pty.GetsizeFull(in)
	if err != nil {
		return 0, err
	}

	ptmx, err := pty.StartWithSize(cmd, size)
	if err != nil {
		return 0, err
	}

	defer ptmx.Close() //nolint:errcheck // nothing left to do with a pseudo-terminal that will not close

	// Follow the window: a full-screen program redraws when its size changes.
	resized := make(chan os.Signal, 1)
	signal.Notify(resized, syscall.SIGWINCH)

	stop, stopped := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(stopped)

		for {
			select {
			case <-resized:
				_ = pty.InheritSize(in, ptmx)
			case <-stop:
				return
			}
		}
	}()

	// Before the pseudo-terminal closes, nobody may still be resizing it.
	defer func() {
		signal.Stop(resized)
		close(stop)
		<-stopped
	}()

	// Raw: every key, Ctrl-C included, belongs to the program on the other side.
	saved, err := term.MakeRaw(stdin)
	if err != nil {
		return 0, err
	}

	defer term.Restore(stdin, saved) //nolint:errcheck // the terminal is the user's again either way

	keys := io.Writer(ptmx)
	if input != nil {
		keys = input(ptmx)
	}

	go io.Copy(keys, in) //nolint:errcheck // ends when the pseudo-terminal closes

	// Reading fails with EIO once the command has gone: that is the end, not an error.
	_, _ = io.Copy(filter(out), ptmx)

	return exitCode(cmd.Wait())
}

func exitCode(err error) (int, error) {
	var exit *exec.ExitError

	switch {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	default:
		return 0, err
	}
}
