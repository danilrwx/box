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
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/danilrwx/box/internal/shell"
)

// Machine is a target with its type applied: everything needed to reach it.
type Machine struct {
	Name string
	Type string
	// Label says in a few words which machine this is, for a person.
	Label string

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

	// Sync are the files to keep in step.
	Sync []SyncFile
	// Secrets are in the order of their paths.
	Secrets []Secret
}

// SyncFile is a file under the home here and where it goes under the home
// there.
type SyncFile struct {
	Here, There string
}

// Secret is a file for the time of a session: Path relative to the home on the
// machine, Command run on this computer for its content.
type Secret struct {
	Path    string
	Command string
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

	// A name that is not configured is a host for ssh to find: "box server" works
	// with nothing but ~/.ssh/config.

	machine, err := target.machine(name)
	if err == nil && target.Via != "" {
		err = f.via(&machine, target)
	}

	if err != nil {
		return Machine{}, fmt.Errorf("target %q: %w", name, err)
	}

	return machine, nil
}

// reach is what gets to the machine from wherever it runs: ssh fills in %h
// and %p.
const (
	reachHost = "-W %h:%p"
	reachD8   = "d8 v port-forward --stdio=true %h %p"
)

// via moves the reaching to another target. This computer then needs nothing
// but ssh: the d8 binary and the cluster credentials stay on that machine.
func (f *File) via(m *Machine, target Target) error {
	through, ok := f.Targets[target.Via]
	if !ok {
		return fmt.Errorf("via: %q: there is no such target", target.Via)
	}

	if through.Via != "" {
		return errors.New("via goes through one target, not a chain")
	}

	hop, err := through.machine(target.Via)
	if err != nil {
		return fmt.Errorf("via %q: %w", target.Via, err)
	}

	var remote string

	switch m.Type {
	case "ssh":
		remote = reachHost
	case "d8":
		remote = shell.Quote(reachD8)
	default:
		return fmt.Errorf("via is for the ssh and d8 types, not %q", m.Type)
	}

	words := []string{"ssh"}

	if hop.Multiplex {
		// %%C: this line is a ProxyCommand, where ssh reads % itself first.
		words = append(words, "-o", "ControlMaster=auto", "-o", "ControlPath=~/.ssh/box-%%C", "-o", "ControlPersist=10m")
	}

	words = append(words, hop.SSHArgs...)
	words = append(words, hop.Destination)

	proxy := "ProxyCommand=" + shell.Join(words) + " " + remote

	// The type's own way in is replaced; what the target added stays.
	args := []string{"-o", proxy}

	for i := 0; i < len(m.SSHArgs); i++ {
		if m.SSHArgs[i] == "-o" && i+1 < len(m.SSHArgs) && strings.HasPrefix(m.SSHArgs[i+1], "ProxyCommand=") {
			i++

			continue
		}

		args = append(args, m.SSHArgs[i])
	}

	m.SSHArgs = args

	m.Label += ", through " + target.Via

	// The machine in the middle comes up first.
	if hop.Start != "" {
		if m.Start != "" {
			m.Start = hop.Start + " && " + m.Start
		} else {
			m.Start = hop.Start
		}
	}

	return nil
}

func (t Target) machine(name string) (Machine, error) {
	kind := t.Type
	if kind == "" {
		kind = "ssh"
	}

	machine := Machine{Name: name, Type: kind, Multiplex: true}

	var err error

	switch kind {
	case "ssh":
		err = t.ssh(&machine)
	case "lima":
		err = t.lima(&machine)
	case "d8":
		err = t.d8(&machine)
	default:
		err = fmt.Errorf(`type %q: use "ssh", "lima" or "d8"`, kind)
	}

	if err != nil {
		return Machine{}, err
	}

	return t.finish(machine)
}

// ssh: any host ssh can reach, by its own configuration.
func (t Target) ssh(m *Machine) error {
	if t.Instance != "" || t.VM != "" || t.Namespace != "" {
		return fmt.Errorf("instance, vm and namespace belong to the lima and d8 types")
	}

	m.Destination = t.Host
	if m.Destination == "" {
		m.Destination = m.Name
	}

	m.Label = "host " + m.Destination

	return nil
}

// lima: a VM on this computer. Lima writes an ssh configuration per instance,
// with its own shared connection.
func (t Target) lima(m *Machine) error {
	if t.Host != "" || t.User != "" || t.VM != "" || t.Namespace != "" {
		return fmt.Errorf("the lima type takes instance only")
	}

	instance := t.Instance
	if instance == "" {
		instance = "default"
	}

	if !wordRE.MatchString(instance) {
		return fmt.Errorf("instance %q is not a Lima instance name", instance)
	}

	m.Destination = "lima-" + instance
	m.Label = "Lima instance " + instance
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
		return fmt.Errorf("the d8 type takes vm, namespace and user")
	}

	if !wordRE.MatchString(t.VM) || !wordRE.MatchString(t.Namespace) {
		return fmt.Errorf("the d8 type needs vm and namespace")
	}

	m.Destination = t.VM + "." + t.Namespace
	m.Label = "VM " + t.VM + " in namespace " + t.Namespace
	m.SSHArgs = []string{"-o", "ProxyCommand=" + reachD8}

	return nil
}

// finish applies what the target itself says, over the type.
func (t Target) finish(m Machine) (Machine, error) {
	if t.User != "" {
		if !wordRE.MatchString(t.User) {
			return Machine{}, fmt.Errorf("user %q is not a user name", t.User)
		}

		m.Destination = t.User + "@" + m.Destination
	}

	m.SSHArgs = append(m.SSHArgs, t.SSH...)

	for _, entry := range t.Sync {
		here, err := underHome("sync", entry.Here)
		if err != nil {
			return Machine{}, err
		}

		there, err := underHome("sync", entry.There)
		if err != nil {
			return Machine{}, err
		}

		m.Sync = append(m.Sync, SyncFile{Here: here, There: there})
	}

	for _, path := range slices.Sorted(maps.Keys(t.Secrets)) {
		rel, err := underHome("secrets", path)
		if err != nil {
			return Machine{}, err
		}

		if slices.ContainsFunc(m.Sync, func(f SyncFile) bool { return f.There == rel }) {
			return Machine{}, fmt.Errorf("%q is both in sync and in secrets", path)
		}

		if strings.TrimSpace(t.Secrets[path]) == "" {
			return Machine{}, fmt.Errorf("secrets %q: no command to get it with", path)
		}

		m.Secrets = append(m.Secrets, Secret{Path: rel, Command: t.Secrets[path]})
	}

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

// underHome takes "~/dir/file" and returns "dir/file".
func underHome(key, path string) (string, error) {
	rel, ok := strings.CutPrefix(path, "~/")
	if !ok || rel == "" || filepath.Clean(rel) != rel || strings.HasPrefix(rel, "..") {
		return "", fmt.Errorf("%s %q: a plain path under the home, like ~/.config/app/token", key, path)
	}

	return rel, nil
}

// ValidSession reports whether name can be a tmux session name here.
func ValidSession(name string) bool { return sessionRE.MatchString(name) }
