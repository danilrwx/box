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
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"
)

// hold starts cmd, a keeper on the machine (ssh.Keep), hands it the content and
// keeps it alive with a line every beat. The returned function lets go: the
// keeper sees its input end and removes the secret.
func hold(cmd *exec.Cmd, content []byte, beat time.Duration) (func(), error) {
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

	// The keeper says "ready" once the secret is in place; anything else is it
	// giving up, with the reason on stderr.
	_, err = stdin.Write(content)

	if answer, _ := bufio.NewReader(stdout).ReadString('\n'); err != nil || answer != "ready\n" {
		_ = stdin.Close()
		_ = cmd.Wait()

		return nil, errors.New(firstLine(complaint.String(), "the machine did not take it"))
	}

	stop, stopped := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(stopped)

		ticker := time.NewTicker(beat)
		defer ticker.Stop()

		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				if _, err := io.WriteString(stdin, "\n"); err != nil {
					return
				}
			}
		}
	}()

	return func() {
		close(stop)
		<-stopped

		_ = stdin.Close()
		_ = cmd.Wait()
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
