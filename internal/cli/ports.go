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
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"

	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/ssh"
)

// maxPorts is how many ports of a machine one session brings here at most:
// those of the target and those that pages asked for, together.
const maxPorts = 16

// ports are the machine's ports that answer on this computer's localhost for
// the session: those the target lists, and those a page that is opened here
// turns out to need.
type ports struct {
	app     *App
	machine config.Machine
	home    string

	mu   sync.Mutex
	made map[int]int // the port here to the port there
}

func (a *App) ports(machine config.Machine) *ports {
	return &ports{app: a, machine: machine, home: a.Getenv("HOME"), made: map[int]int{}}
}

// bring makes the machine's port there answer on this computer's port here.
// It asks the connection that is open; one that is brought already is there.
func (p *ports) bring(here, there int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if was, ok := p.made[here]; ok {
		if was == there {
			return nil
		}

		return fmt.Errorf("port %d of this computer already leads to port %d of the machine", here, was)
	}

	if len(p.made) >= maxPorts {
		return fmt.Errorf("%d ports are brought here already", maxPorts)
	}

	if err := p.app.Probe(ssh.Forward(p.machine, p.home, here, there)); err != nil {
		return fmt.Errorf("port %d of this computer is taken, or the connection has gone", here)
	}

	p.made[here] = there

	return nil
}

// close takes them all away again.
func (p *ports) close() {
	p.mu.Lock()
	defer p.mu.Unlock()

	for here, there := range p.made {
		_ = p.app.Probe(ssh.Unforward(p.machine, p.home, here, there))
	}

	p.made = map[int]int{}
}

// loopbackPorts are the ports of the machine itself that an address leads to:
// its own, if it names localhost, and those of the addresses it carries along.
// A page of a sign-in is an address elsewhere that says where to come back to,
// "redirect_uri=http://localhost:7171/...", and coming back has to work.
func loopbackPorts(address string) []int {
	var found []int

	add := func(raw string) {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Scheme != "http" && parsed.Scheme != "https" {
			return
		}

		if !loopback(parsed.Hostname()) {
			return
		}

		port, err := strconv.Atoi(parsed.Port())
		if err != nil || port < 1024 || port > 65535 {
			return
		}

		for _, known := range found {
			if known == port {
				return
			}
		}

		found = append(found, port)
	}

	add(address)

	if parsed, err := url.Parse(address); err == nil {
		for _, values := range parsed.Query() {
			for _, value := range values {
				if strings.HasPrefix(value, "http://") || strings.HasPrefix(value, "https://") {
					add(value)
				}
			}
		}
	}

	if len(found) > 4 {
		found = found[:4]
	}

	return found
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}

	ip := net.ParseIP(host)

	return ip != nil && ip.IsLoopback()
}
