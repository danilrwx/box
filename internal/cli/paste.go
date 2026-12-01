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
	"os/exec"

	"github.com/danilrwx/box/internal/paste"
)

// pasteChannel starts the machine's end of the image channel and answers it
// from images. The returned function ends both.
func pasteChannel(argv []string, images paste.Clipboard) (func(), error) {
	cmd := exec.Command(argv[0], argv[1:]...)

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

	questions := bufio.NewReader(stdout)
	if line, _ := questions.ReadString('\n'); line != "ready\n" {
		_ = stdin.Close()
		_ = cmd.Wait()

		return nil, errors.New(firstLine(complaint.String(), "the machine did not start its end"))
	}

	served := make(chan struct{})

	go func() {
		defer close(served)

		_ = paste.Serve(questions, stdin, images, secretIdle/3)
	}()

	return func() {
		_ = stdin.Close()
		_ = cmd.Wait()

		<-served
	}, nil
}
