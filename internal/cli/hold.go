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
	"time"
)

// keeping is one keeper running on the machine (ssh.Keep), with the content in
// its hands.
type keeping struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
}

// keep starts a keeper and hands it the content. The keeper says "ready" once
// the secret is in place; anything else is it giving up, with the reason on
// stderr.
func keep(cmd *exec.Cmd, content []byte) (*keeping, error) {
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

	_, err = stdin.Write(content)

	if answer, _ := bufio.NewReader(stdout).ReadString('\n'); err != nil || answer != "ready\n" {
		_ = stdin.Close()
		_ = cmd.Wait()

		return nil, errors.New(firstLine(complaint.String(), "the machine did not take it"))
	}

	return &keeping{cmd: cmd, stdin: stdin}, nil
}

// alive tells the keeper we are still here. It fails once the keeper is gone.
func (k *keeping) alive() bool {
	_, err := io.WriteString(k.stdin, "\n")

	return err == nil
}

// end lets go: the keeper sees its input end and removes the secret.
func (k *keeping) end() {
	_ = k.stdin.Close()
	_ = k.cmd.Wait()
}

// hold puts the content on the machine with a keeper that start makes, and
// keeps the keeper alive with a line every beat. The returned function lets go.
//
// A keeper that is gone while we are still here gave up on a line that went
// silent: the computer slept, or the network was away for a while. The content
// is then put back, again with every beat until it is there, so that waking up
// is enough to have it again.
func hold(start func(context.Context) *exec.Cmd, content []byte, beat time.Duration) (func(), error) {
	ctx, cancel := context.WithCancel(context.Background())

	keeper, err := keep(start(ctx), content)
	if err != nil {
		cancel()

		return nil, err
	}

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
				keeper, _ = keep(start(ctx), content)
			}
		}
	}()

	return func() {
		// Whatever is being started now is not waited for.
		cancel()
		close(stop)
		<-stopped
	}, nil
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
