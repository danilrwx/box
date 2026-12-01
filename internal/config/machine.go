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

package config

import (
	"fmt"
	"regexp"
)

// Machine is a target with its preset applied: everything needed to reach it.
type Machine struct {
	Name   string
	Preset string

	// Destination and SSHArgs are what ssh is given: ssh SSHArgs... Destination.
	Destination string
	SSHArgs     []string

	// Multiplex says box keeps one shared connection to the machine itself.
	// Lima already does, in its own ssh configuration.
	Multiplex bool

	Start string
	Stop  string

	// Session is the tmux session to attach to, or empty for a login shell.
	Session string
	Dir     string
}

var (
	// What may be handed to ssh as a destination without being a target.
	hostRE    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*(@[A-Za-z0-9][A-Za-z0-9._-]*)?$`)
	sessionRE = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// What goes into a command line or a ProxyCommand unquoted.
	wordRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
)

// Machine resolves the target called name.
func (f *File) Machine(name string) (Machine, error) {
	target, ok := f.Targets[name]
	if !ok && !hostRE.MatchString(name) {
		return Machine{}, fmt.Errorf("there is no target %q", name)
	}

	// A name that is not configured is a host for ssh to find: "box xeon" works
	// with nothing but ~/.ssh/config.

	machine, err := target.machine(name)
	if err != nil {
		return Machine{}, fmt.Errorf("target %q: %w", name, err)
	}

	return machine, nil
}

func (t Target) machine(name string) (Machine, error) {
	preset := t.Preset
	if preset == "" {
		preset = "ssh"
	}

	machine := Machine{Name: name, Preset: preset, Multiplex: true}

	var err error

	switch preset {
	case "ssh":
		err = t.ssh(&machine)
	case "lima":
		err = t.lima(&machine)
	case "d8":
		err = t.d8(&machine)
	default:
		err = fmt.Errorf(`preset %q: use "ssh", "lima" or "d8"`, preset)
	}

	if err != nil {
		return Machine{}, err
	}

	return t.finish(machine)
}

// ssh: any host ssh can reach, by its own configuration.
func (t Target) ssh(m *Machine) error {
	if t.Instance != "" || t.VM != "" || t.Namespace != "" {
		return fmt.Errorf("instance, vm and namespace belong to the lima and d8 presets")
	}

	m.Destination = t.Host
	if m.Destination == "" {
		m.Destination = m.Name
	}

	return nil
}

// lima: a VM on this computer. Lima writes an ssh configuration per instance,
// with its own shared connection.
func (t Target) lima(m *Machine) error {
	if t.Host != "" || t.User != "" || t.VM != "" || t.Namespace != "" {
		return fmt.Errorf("the lima preset takes instance only")
	}

	instance := t.Instance
	if instance == "" {
		instance = "default"
	}

	if !wordRE.MatchString(instance) {
		return fmt.Errorf("instance %q is not a Lima instance name", instance)
	}

	m.Destination = "lima-" + instance
	m.SSHArgs = []string{"-F", "~/.lima/" + instance + "/ssh.config"}
	m.Multiplex = false
	m.Start = "limactl list --format '{{.Status}}' " + instance + " | grep -qx Running || limactl start " + instance
	m.Stop = "limactl stop " + instance

	return nil
}

// d8: a VM in Deckhouse Virtualization, reached through the Kubernetes API the
// way "d8 v ssh" does it.
func (t Target) d8(m *Machine) error {
	if t.Host != "" || t.Instance != "" {
		return fmt.Errorf("the d8 preset takes vm, namespace and user")
	}

	if !wordRE.MatchString(t.VM) || !wordRE.MatchString(t.Namespace) {
		return fmt.Errorf("the d8 preset needs vm and namespace")
	}

	m.Destination = t.VM + "." + t.Namespace
	m.SSHArgs = []string{"-o", "ProxyCommand=d8 v port-forward --stdio=true %h %p"}

	return nil
}

// finish applies what the target itself says, over the preset.
func (t Target) finish(m Machine) (Machine, error) {
	if t.User != "" {
		if !wordRE.MatchString(t.User) {
			return Machine{}, fmt.Errorf("user %q is not a user name", t.User)
		}

		m.Destination = t.User + "@" + m.Destination
	}

	m.SSHArgs = append(m.SSHArgs, t.SSH...)

	switch {
	case t.Agent == nil:
	case *t.Agent:
		m.SSHArgs = append(m.SSHArgs, "-A")
	default:
		m.SSHArgs = append(m.SSHArgs, "-a")
	}

	if t.Start != "" {
		m.Start = t.Start
	}

	if t.Stop != "" {
		m.Stop = t.Stop
	}

	if t.Tmux == nil || *t.Tmux {
		m.Session = t.Session
		if m.Session == "" {
			m.Session = "work"
		}

		if !sessionRE.MatchString(m.Session) {
			return Machine{}, fmt.Errorf("session %q: letters, digits, - and _", m.Session)
		}

		m.Dir = t.Dir
	} else if t.Session != "" || t.Dir != "" {
		return Machine{}, fmt.Errorf("session and dir need tmux")
	}

	return m, nil
}

// ValidSession reports whether name can be a tmux session name here.
func ValidSession(name string) bool { return sessionRE.MatchString(name) }
