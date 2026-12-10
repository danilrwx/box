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
	"os/exec"
	"time"

	"github.com/danilrwx/box/internal/paste"
)

// pasteRetry is how long box waits before it starts the machine's end again.
var pasteRetry = 3 * time.Second

// channel is one run of the machine's end.
type channel struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	questions *channelReader
}

type channelReader struct {
	*bufio.Reader
	stream interface{ SetReadDeadline(time.Time) error }
}

func (r *channelReader) SetReadDeadline(deadline time.Time) error {
	return r.stream.SetReadDeadline(deadline)
}

func startChannel(argv []string) (*channel, error) {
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

	cmd.Stderr = diagnosticWriter(&complaint)
	cmd.WaitDelay = time.Second

	if err := cmd.Start(); err != nil {
		return nil, err
	}

	stream, ok := stdout.(interface{ SetReadDeadline(time.Time) error })
	if !ok {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()

		return nil, errors.New("cannot set a deadline on the channel")
	}

	questions := &channelReader{Reader: bufio.NewReader(stdout), stream: stream}
	if err := questions.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()

		return nil, err
	}

	line, err := questions.ReadSlice('\n')

	clearErr := questions.SetReadDeadline(time.Time{})
	if err != nil || clearErr != nil || !bytes.Equal(line, []byte("ready\n")) {
		_ = cmd.Process.Kill()
		_ = stdin.Close()
		_ = cmd.Wait()

		return nil, fmt.Errorf("%q", firstLine(complaint.String(), "the machine did not start its end"))
	}

	return &channel{cmd: cmd, stdin: stdin, questions: questions}, nil
}

func (c *channel) close() {
	timer := time.AfterFunc(5*time.Second, func() { _ = c.cmd.Process.Kill() })
	defer timer.Stop()

	_ = c.stdin.Close()
	_ = c.cmd.Wait()
}

// pasteChannel starts the machine's end of the image channel and answers it
// from images. The returned function ends it for good.
func pasteChannel(argv []string, images paste.Clipboard, copyText func([]byte) bool) (func(), error) {
	return keepChannel(argv, func(c *channel) {
		_ = paste.Serve(c.questions, c.stdin, images, copyText, secretIdle/3)
	})
}

// keepChannel starts the machine's end of a channel and serves it. If that end
// goes while the session lasts (the machine was restarted, the link broke for
// a while) it is started again. The returned function ends it for good.
func keepChannel(argv []string, serve func(*channel)) (func(), error) {
	current, err := startChannel(argv)
	if err != nil {
		return nil, err
	}

	stop, stopped := make(chan struct{}), make(chan struct{})

	go func() {
		defer close(stopped)

		for {
			served := make(chan struct{})

			go func(c *channel) {
				defer close(served)

				serve(c)
			}(current)

			select {
			case <-stop:
				current.close()
				<-served

				return
			case <-served:
				current.close()
			}

			for current = nil; current == nil; {
				select {
				case <-stop:
					return
				case <-time.After(pasteRetry):
				}

				current, _ = startChannel(argv)
			}
		}
	}()

	return func() {
		close(stop)
		<-stopped
	}, nil
}
