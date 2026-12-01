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
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"golang.org/x/term"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/ssh"
)

// sudo prepares the way to a machine that is reached through sudo on another
// one: the ProxyCommand finds box and the password in the environment. The
// password is asked for only when it will be used. The returned function
// forgets it.
func (a *App) sudo(machine config.Machine) (func(), error) {
	home := a.Getenv("HOME")
	forget := func() { _ = a.Setenv(config.SudoPasswordEnv, "") }

	if err := a.Setenv(config.ExeEnv, a.Exe); err != nil {
		return nil, err
	}

	// A connection that is already open goes around the ProxyCommand; so does a
	// sudo that asks nothing.
	if machine.Multiplex && a.Probe(ssh.Check(machine, home)) == nil {
		return forget, nil
	}

	if a.Probe(ssh.SudoFree(machine.Sudo.On, home)) == nil {
		return forget, nil
	}

	var (
		password []byte
		err      error
	)

	if command := machine.Sudo.PasswordCommand; command != "" {
		password, err = a.Secret(command)
	} else {
		password, err = a.Password(fmt.Sprintf("sudo password on %s: ", machine.Sudo.On.Name))
	}

	if err != nil {
		return nil, fmt.Errorf("sudo password for %q: %w", machine.Sudo.On.Name, err)
	}

	// One line is what sudo reads; a store's trailing newline is not part of it.
	password, _, _ = bytes.Cut(password, []byte("\n"))

	return forget, a.Setenv(config.SudoPasswordEnv, string(password))
}

// proxy is "box _proxy COMMAND...", the ProxyCommand of such a target. It runs
// the command with the password as the first line of its input and our own
// input after it, and ends when the command does: a sudo that said no must not
// leave ssh waiting for a connection that will never come.
func proxy(argv []string, password string, in io.Reader, out, complaints io.Writer) (int, error) {
	if len(argv) == 0 {
		return 0, errors.New("_proxy needs a command")
	}

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Stdout, cmd.Stderr = out, complaints

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}

	if err := cmd.Start(); err != nil {
		return 0, err
	}

	go func() {
		if _, err := io.WriteString(stdin, password+"\n"); err == nil {
			_, _ = io.Copy(stdin, in)
		}

		_ = stdin.Close()
	}()

	var exit *exec.ExitError

	switch err := cmd.Wait(); {
	case err == nil:
		return 0, nil
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	default:
		return 0, err
	}
}

// terminal is where a ProxyCommand can still say what went wrong. ssh sends the
// standard error of a ProxyCommand to /dev/null when it keeps the connection
// (ControlPersist), so a refused password or a missing tool on the way would
// show as nothing but "Connection closed". The terminal itself is still there.
func terminal() io.Writer {
	if tty, err := os.OpenFile("/dev/tty", os.O_WRONLY, 0); err == nil {
		return prefixed{tty}
	}

	return os.Stderr
}

// prefixed marks lines that come from the machine in the middle. They arrive on
// a terminal in raw mode, where a line feed alone does not return the carriage.
type prefixed struct{ w io.Writer }

func (p prefixed) Write(text []byte) (int, error) {
	shown := bytes.ReplaceAll(text, []byte("\n"), []byte("\r\n"))
	if _, err := p.w.Write(append([]byte("box: on the way: "), shown...)); err != nil {
		return 0, err
	}

	return len(text), nil
}

// password reads a line from the terminal without showing it.
func password(prompt string) ([]byte, error) {
	fmt.Fprint(os.Stderr, prompt)

	line, err := term.ReadPassword(int(os.Stdin.Fd()))

	fmt.Fprintln(os.Stderr)

	return line, err
}

// probe runs a command for its exit code alone.
func probe(argv []string) error {
	return exec.Command(argv[0], argv[1:]...).Run()
}
