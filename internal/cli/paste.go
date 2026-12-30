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
	"os/exec"
	"time"

	"github.com/danilrwx/box/internal/paste"
)

const (
	channelRetry = 3 * time.Second
	channelBeat  = secretIdle / 3
	channelIdle  = 4 * channelBeat
)

// channel is one run of the machine's end.
type channel struct {
	cmd       *exec.Cmd
	stdin     io.WriteCloser
	questions *channelReader
	pongs     chan struct{}
}

type channelReader struct {
	*bufio.Reader
	stream interface{ SetReadDeadline(time.Time) error }
}

func (r *channelReader) SetReadDeadline(deadline time.Time) error {
	return r.stream.SetReadDeadline(deadline)
}

func startChannel(ctx context.Context, argv []string) (*channel, error) {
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

	stop := context.AfterFunc(ctx, func() { _ = cmd.Process.Kill() })
	defer stop()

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

	return &channel{cmd: cmd, stdin: stdin, questions: questions, pongs: make(chan struct{}, 1)}, nil
}

func (c *channel) close() {
	timer := time.AfterFunc(5*time.Second, func() { _ = c.cmd.Process.Kill() })
	defer timer.Stop()

	_ = c.stdin.Close()
	_ = c.cmd.Wait()
}

// pong records a reply without blocking the channel reader.
func (c *channel) pong() {
	select {
	case c.pongs <- struct{}{}:
	default:
	}
}

// serveUntilIdle supervises a single remote helper.
func (c *channel) serveUntilIdle(ctx context.Context, idle time.Duration, now func() time.Time, serve func(*channel)) {
	// The monotonic clock can stop during laptop sleep. The remote helper's
	// idle timeout keeps running, so also check wall time after waking.
	lastCheck := now().Round(0)

	check := time.NewTicker(time.Second)
	defer check.Stop()

	served := make(chan struct{})
	go func() {
		defer close(served)

		serve(c)
	}()

	timer := time.NewTimer(idle)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
		case <-served:
		case <-timer.C:
		case <-check.C:
			wall := now().Round(0)
			if wall.Sub(lastCheck) < secretIdle {
				lastCheck = wall
				continue
			}
		case <-c.pongs:
			timer.Reset(idle)
			continue
		}

		c.close()
		<-served

		return
	}
}

// pasteChannel starts the machine's end of the image channel and answers it
// from images. The returned function ends it for good.
func pasteChannel(argv []string, images paste.Clipboard, copyText func([]byte) bool) (func(), error) {
	return keepChannel(argv, channelRetry, channelIdle, time.Now, func(c *channel) {
		_ = paste.Serve(c.questions, c.stdin, images, copyText, c.pong, channelBeat)
	})
}

// keepChannel retries even when the first startup failed. The caller reports
// that error and releases the supervisor when the interactive session ends.
func keepChannel(argv []string, retry, idle time.Duration, now func() time.Time, serve func(*channel)) (func(), error) {
	ctx, cancel := context.WithCancel(context.Background())
	current, initialErr := startChannel(ctx, argv)
	stopped := make(chan struct{})

	go func() {
		defer close(stopped)

		for {
			if current != nil {
				current.serveUntilIdle(ctx, idle, now, serve)
			}

			select {
			case <-ctx.Done():
				return
			case <-time.After(retry):
			}

			current, _ = startChannel(ctx, argv)
		}
	}()

	return func() {
		cancel()
		<-stopped
	}, initialErr
}
