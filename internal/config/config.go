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

// Package config reads the targets from a YAML file: the machines box can lead to.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Reserved are the words box takes for itself; a target cannot have one as its
// name.
var Reserved = []string{"ls", "list", "up", "down", "default", "version", "help", "h", "completion"}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// File is the configuration as it is written, in YAML.
type File struct {
	// Default is the target of a bare "box". With one target it may be left out.
	Default string            `yaml:"default"`
	Targets map[string]Target `yaml:"targets"`
}

// Target describes one machine. Its type fills in what that kind of machine
// always needs; every field below overrides it.
type Target struct {
	// Type is the kind of machine, which is to say how its SSH server is
	// reached: "ssh" (the default) for a host with an address, "lima" for a Lima
	// VM on this computer, "d8" for a VM in Deckhouse Virtualization, "docker"
	// or "podman" for a container and "k8s" for a pod. box works with SSH machines only: a
	// container or a pod must have an SSH server in its image.
	Type string `yaml:"type"`

	// Host is what ssh is given. For the ssh type it defaults to the target's
	// name, so a host from ~/.ssh/config needs no fields at all.
	Host string `yaml:"host"`
	User string `yaml:"user"`
	// Port is the SSH port when it is not 22: a container that publishes one.
	Port int `yaml:"port"`

	// Instance is the Lima instance; "default" when empty.
	Instance string `yaml:"instance"`

	// VM and Namespace name a virtual machine in Deckhouse Virtualization.
	VM        string `yaml:"vm"`
	Namespace string `yaml:"namespace"`

	// Container is the Docker container, or the container in the pod when it has
	// several. Pod and Context name the pod and the kubectl context.
	Container string `yaml:"container"`
	Pod       string `yaml:"pod"`
	Context   string `yaml:"context"`

	// Via names another target to go through: what reaches this machine (a jump,
	// or the d8 command) runs there, not on this computer.
	Via string `yaml:"via"`

	// Sudo says that what box runs on this machine for another target (the d8
	// command of a target that names this one in via) needs root: the cluster
	// credentials are root's. SudoPassword is a command on this computer that
	// prints the password; without it box asks in the terminal, and only when
	// sudo there wants one.
	Sudo         bool   `yaml:"sudo"`
	SudoPassword string `yaml:"sudo_password"`

	// Sync are files under this computer's home that box keeps the same on the
	// machine: when a session opens and whenever one changes while it is open.
	// For what is made here and needed there: a signed SSH certificate, a list
	// of hosts. An entry is a path, the same on both sides, or "from" and "to".
	Sync []SyncEntry `yaml:"sync"`
	// Share is a folder under this computer's home that box keeps the same as
	// one on the machine, both ways, while a session is open.
	Share *SyncEntry `yaml:"share"`

	// Secrets are files that exist on the machine only while a session is open:
	// the path under the home there, and the command on this computer that
	// prints the content (a password manager). They are kept in memory on the
	// machine and are gone when the session ends or the connection is lost.
	Secrets []SecretEntry `yaml:"secrets"`

	// OnSilence says what becomes of the secrets and the variables when the
	// connection goes silent, as it does while this computer sleeps: "clear" (the
	// default) removes them from the machine after half a minute and puts them
	// back when the connection is heard again, "keep" leaves them there until the
	// session ends.
	OnSilence string `yaml:"on_silence"`

	// Env are environment variables for programs on the machine, there while a
	// session is open: a name, and a value or the command on this computer that
	// prints it. A program gets them when it is started through box-env.
	Env []EnvEntry `yaml:"env"`

	// Images lets a program on the machine paste an image from this computer's
	// clipboard, a screenshot into a coding agent. It is on unless set to false:
	// box then puts no xclip, wl-paste and wl-copy of its own on the machine.
	Images *bool `yaml:"images"`
	// Notifications lets programs on the machine show notifications on this
	// computer. Unset means yes.
	Notifications *bool `yaml:"notifications"`
	// Open lets programs on the machine open things on this computer: web
	// addresses in its browser, pictures and films in its viewers. Unset means
	// no: a machine that opens things here has to be one you trust.
	Open bool `yaml:"open"`
	// Ports are ports of the machine that answer on this computer's localhost
	// while a session is open: a number, the same on both sides, or
	// "here:there".
	Ports []PortEntry `yaml:"ports"`

	// SSH are extra arguments for ssh, before the host.
	SSH []string `yaml:"ssh"`

	// Agent forwards the SSH agent (true), forbids it (false), or leaves the
	// decision to the ssh configuration when unset.
	Agent *bool `yaml:"agent"`

	// Start brings the machine up if it is not; it runs before every connection,
	// so it must be safe to repeat. Stop is for "box down".
	Start string `yaml:"start"`
	Stop  string `yaml:"stop"`

	// Multiplexer is what holds the session on the machine: "tmux", "zellij" or
	// "herdr", or "none" for a plain login shell. Left out, it is tmux where the
	// machine has it and a shell where it does not. Attach is a command of your
	// own instead, with {session} where the session's name goes.
	Multiplexer string `yaml:"multiplexer"`
	Attach      string `yaml:"attach"`

	// Session is the session a bare "box TARGET" attaches to; "work" when empty.
	// Dir is where it starts.
	Session string `yaml:"session"`
	Dir     string `yaml:"dir"`
}

// Path is where the configuration lives: $BOX_CONFIG, or box/config.yaml in the
// user's configuration directory.
func Path(getenv func(string) string) (string, error) {
	if path := getenv("BOX_CONFIG"); path != "" {
		return path, nil
	}

	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "box", "config.yaml"), nil
	}

	home := getenv("HOME")
	if home == "" {
		return "", errors.New("HOME is not set")
	}

	return filepath.Join(home, ".config", "box", "config.yaml"), nil
}

// Load reads and checks the file at path.
func Load(path string) (*File, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	return Parse(string(data))
}

// Parse reads and checks a configuration.
func Parse(text string) (*File, error) {
	var file File

	// A misspelt key would otherwise be a setting that silently does nothing.
	decoder := yaml.NewDecoder(strings.NewReader(text))
	decoder.KnownFields(true)

	if err := decoder.Decode(&file); err != nil && !errors.Is(err, io.EOF) {
		return nil, plain(err)
	}

	if err := file.check(); err != nil {
		return nil, err
	}

	return &file, nil
}

// Names lists the targets in alphabetical order.
func (f *File) Names() []string {
	names := make([]string, 0, len(f.Targets))
	for name := range f.Targets {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}

// DefaultName is the target of a bare "box".
func (f *File) DefaultName() (string, error) {
	switch {
	case f.Default != "":
		return f.Default, nil
	case len(f.Targets) == 1:
		return f.Names()[0], nil
	case len(f.Targets) == 0:
		return "", errors.New("no targets are configured")
	default:
		return "", errors.New(`several targets and no default: choose one with "box default TARGET"`)
	}
}

var defaultLineRE = regexp.MustCompile(`(?m)^default:[^#\n]*?([ \t]+#[^\n]*)?$`)

// WithDefault returns the configuration text with name as the target of a bare
// "box". Only that one line changes, or is added at the top: the rest of the
// file, comments and all, is the user's and stays as written.
func WithDefault(text, name string) (string, error) {
	file, err := Parse(text)
	if err != nil {
		return "", err
	}

	if _, ok := file.Targets[name]; !ok {
		return "", fmt.Errorf("there is no target %q", name)
	}

	line := "default: " + name

	if defaultLineRE.MatchString(text) {
		done := false

		// The first such line is the key; a later one would be inside a block.
		text = defaultLineRE.ReplaceAllStringFunc(text, func(old string) string {
			if done {
				return old
			}

			done = true

			return line + defaultLineRE.FindStringSubmatch(old)[1]
		})
	} else {
		text = line + "\n\n" + text
	}

	// What is written must read back as what was asked for.
	if changed, err := Parse(text); err != nil || changed.Default != name {
		return "", fmt.Errorf("could not set the default in this file; write %q in it by hand", line)
	}

	return text, nil
}

func (f *File) check() error {
	for _, name := range f.Names() {
		if !nameRE.MatchString(name) {
			return fmt.Errorf("target %q: a name is lower-case letters, digits, - and _", name)
		}

		if slices.Contains(Reserved, name) {
			return fmt.Errorf("target %q: this word is a box command", name)
		}

		if _, err := f.Machine(name); err != nil {
			return err
		}
	}

	if f.Default != "" {
		if _, ok := f.Targets[f.Default]; !ok {
			return fmt.Errorf("default: %q: there is no such target", f.Default)
		}
	}

	return nil
}

// PortEntry is one port of ports: the one on this computer and the one on the
// machine.
type PortEntry struct {
	Here, There int
}

// UnmarshalYAML reads a number, the same port on both sides, or "here:there".
func (e *PortEntry) UnmarshalYAML(node *yaml.Node) error {
	bad := fmt.Errorf(`line %d: a port is a number, or "here:there", each from 1 to 65535`, node.Line)

	if node.Kind != yaml.ScalarNode {
		return bad
	}

	here, there, both := strings.Cut(node.Value, ":")
	if !both {
		there = here
	}

	var err error
	if e.Here, err = strconv.Atoi(here); err != nil {
		return bad
	}

	if e.There, err = strconv.Atoi(there); err != nil {
		return bad
	}

	return nil
}

// SyncEntry is one file of sync: where it is here and where it goes there.
type SyncEntry struct {
	From string `yaml:"from"`
	To   string `yaml:"to"`
}

// UnmarshalYAML reads a plain path, the same on both sides, or the fields.
func (e *SyncEntry) UnmarshalYAML(node *yaml.Node) error {
	if node.Kind == yaml.ScalarNode {
		e.From, e.To = node.Value, node.Value

		return nil
	}

	// A type of its own, without this method, or decoding would call us again.
	type fields SyncEntry

	var entry fields

	if err := decodeKnown(node, &entry); err != nil {
		return err
	}

	if entry.From == "" {
		return fmt.Errorf(`line %d: a sync entry is a path, or "from" with an optional "to"`, node.Line)
	}

	if entry.To == "" {
		entry.To = entry.From
	}

	*e = SyncEntry(entry)

	return nil
}

// SecretEntry is one secret: the file on the machine and the command here.
type SecretEntry struct {
	Path    string `yaml:"path"`
	Command string `yaml:"command"`
}

// EnvEntry is one variable: its value as it is, or the command here that
// prints it. A value may be empty, so it is told apart from one left out.
type EnvEntry struct {
	Name    string  `yaml:"name"`
	Value   *string `yaml:"value"`
	Command string  `yaml:"command"`
}

// decodeKnown decodes a mapping and refuses keys the struct does not have: a
// custom UnmarshalYAML loses the decoder's own strictness.
func decodeKnown(node *yaml.Node, out any) error {
	text, err := yaml.Marshal(node)
	if err != nil {
		return err
	}

	decoder := yaml.NewDecoder(bytes.NewReader(text))
	decoder.KnownFields(true)

	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("line %d: %w", node.Line, err)
	}

	return nil
}

// renamed are keys that had another name once, and what they are called now.
var renamed = map[string]string{"preset": "type", "tmux": "multiplexer"}

var unknownFieldRE = regexp.MustCompile(`field (\S+) not found in type \S+`)

// plain says a decoding error in the words of the file, not of the program
// that reads it: a key, not a field of a Go type.
func plain(err error) error {
	text := unknownFieldRE.ReplaceAllStringFunc(err.Error(), func(match string) string {
		key := unknownFieldRE.FindStringSubmatch(match)[1]
		if now, ok := renamed[key]; ok {
			return fmt.Sprintf("unknown key %q: it is called %q now", key, now)
		}

		return fmt.Sprintf("unknown key %q", key)
	})

	text = wrongKindRE.ReplaceAllStringFunc(text, func(match string) string {
		kind := wrongKindRE.FindStringSubmatch(match)[1]
		if name, ok := kinds[kind]; ok {
			return name + " does not belong here"
		}

		return "this value does not belong here"
	})

	return errors.New(strings.TrimPrefix(text, "yaml: unmarshal errors:\n  "))
}

var (
	wrongKindRE = regexp.MustCompile("cannot unmarshal !!(\\w+)(?: `[^`]*`)? into \\S+")
	kinds       = map[string]string{
		"seq": "a list", "map": "a mapping", "str": "a string", "int": "a number", "bool": "true or false",
	}
)
