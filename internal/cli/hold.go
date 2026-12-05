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
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// keeping is one keeper running on the machine (ssh.Keep), with the session's
// files in its hands.
type keeping struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	// refused are the files, by their number, whose path a real file has.
	refused []int
}

// keep starts a keeper and hands it the contents, one after another. The
// keeper says "refused N" for a file it will not put there and "ready" once
// the rest are in place; anything else is it giving up, with the reason on
// stderr.
func keep(cmd *exec.Cmd, contents [][]byte) (*keeping, error) {
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}

	var complaint bytes.Buffer

	cmd.Stderr = &complaint

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	k := &keeping{cmd: cmd, stdin: stdin}

	// Written beside the reading: the keeper answers while it still reads.
	written := make(chan error, 1)

	go func() {
		for _, content := range contents {
			if _, err := stdin.Write(content); err != nil {
				written <- err

				return
			}
		}

		written <- nil
	}()

	answers := bufio.NewReader(stdout)

	for {
		answer, err := answers.ReadString('\n')
		if number, refused := strings.CutPrefix(strings.TrimSuffix(answer, "\n"), "refused "); refused {
			if n, convErr := strconv.Atoi(number); convErr == nil {
				k.refused = append(k.refused, n)
			}

			continue
		}

		if err != nil || answer != "ready\n" || <-written != nil {
			_ = stdin.Close()
			_ = cmd.Wait()

			return nil, errors.New(firstLine(complaint.String(), "the machine did not take it"))
		}

		return k, nil
	}
}

// alive tells the keeper we are still here. It fails once the keeper is gone.
func (k *keeping) alive() bool {
	_, err := io.WriteString(k.stdin, "\n")

	return err == nil
}

// end lets go: the keeper sees its input end and removes what it holds.
func (k *keeping) end() {
	_ = k.stdin.Close()
	_ = k.cmd.Wait()
}

// hold puts the contents on the machine with a keeper that start makes, and
// keeps the keeper alive with a line every beat. It returns what lets go, and
// the numbers of the files the machine would not take.
//
// A keeper that is gone while we are still here gave up on a line that went
// silent: the computer slept, or the network was away for a while. The
// contents are then put back, again with every beat until they are there, so
// that waking up is enough to have them again.
func hold(start func(context.Context) *exec.Cmd, contents [][]byte, beat time.Duration) (func(), []int, error) {
	ctx, cancel := context.WithCancel(context.Background())

	keeper, err := keep(start(ctx), contents)
	if err != nil {
		cancel()

		return nil, nil, err
	}

	refused := keeper.refused
	stop, stopped := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(stopped)

		ticker := time.NewTicker(beat)
		defer ticker.Stop()

		for {
			select {
			case <-stop:
				if keeper != nil {
					keeper.end()
				}

				return
			case <-ticker.C:
				if keeper != nil && keeper.alive() {
					continue
				}

				if keeper != nil {
					keeper.end()
				}

				// A connection that is still away fails here, or is cut short
				// by the release below; the next beat tries again.
				keeper, _ = keep(start(ctx), contents)
			}
		}
	}()

	return func() {
		// Whatever is being started now is not waited for.
		cancel()
		close(stop)
		<-stopped
	}, refused, nil
}

// secret runs a command of this computer and returns what it printed. The
// terminal stays with the command: a password manager may ask for a passphrase.
func secret(command string) ([]byte, error) {
	cmd := exec.Command("sh", "-c", command)
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr

	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%q: %w", command, err)
	}

	if len(out) == 0 {
		return nil, fmt.Errorf("%q printed nothing", command)
	}

	return out, nil
}

func firstLine(text, otherwise string) string {
	text = string(bytes.TrimSpace([]byte(text)))
	if text == "" {
		return otherwise
	}

	if line, _, found := bytes.Cut([]byte(text), []byte("\n")); found {
		return string(line)
	}

	return text
}
