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

// Package config reads the targets: the machines box can lead to.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"

	"github.com/BurntSushi/toml"
)

// Reserved are the words box takes for itself; a target cannot have one as its
// name.
var Reserved = []string{"ls", "list", "up", "down", "version", "help", "h", "completion"}

var nameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// File is the configuration as it is written.
type File struct {
	// Default is the target of a bare "box". With one target it may be left out.
	Default string            `toml:"default"`
	Targets map[string]Target `toml:"target"`
}

// Target describes one machine. A preset fills in what its kind of machine
// always needs; every field below overrides it.
type Target struct {
	// Preset is "ssh" (the default), "lima" or "d8".
	Preset string `toml:"preset"`

	// Host is what ssh is given. For the ssh preset it defaults to the target's
	// name, so a host from ~/.ssh/config needs no fields at all.
	Host string `toml:"host"`
	User string `toml:"user"`

	// Instance is the Lima instance; "default" when empty.
	Instance string `toml:"instance"`

	// VM and Namespace name a virtual machine in Deckhouse Virtualization.
	VM        string `toml:"vm"`
	Namespace string `toml:"namespace"`

	// Via names another target to go through: what reaches this machine (a jump,
	// or the d8 command) runs there, not on this computer.
	Via string `toml:"via"`

	// Sync are files under this computer's home that box keeps the same on the
	// machine, at the same path under the home there: when a session opens and
	// whenever one changes while it is open. For what is made here and needed
	// there: a signed SSH certificate, a list of hosts.
	Sync []string `toml:"sync"`

	// Secrets are files that exist on the machine only while a session is open:
	// the path under the home there, and the command on this computer that
	// prints the content (a password manager). They are kept in memory on the
	// machine and are gone when the session ends or the connection is lost.
	Secrets map[string]string `toml:"secrets"`

	// SSH are extra arguments for ssh, before the host.
	SSH []string `toml:"ssh"`

	// Agent forwards the SSH agent (true), forbids it (false), or leaves the
	// decision to the ssh configuration when unset.
	Agent *bool `toml:"agent"`

	// Start brings the machine up if it is not; it runs before every connection,
	// so it must be safe to repeat. Stop is for "box down".
	Start string `toml:"start"`
	Stop  string `toml:"stop"`

	// Session is the tmux session a bare "box TARGET" attaches to; "work" when
	// empty. Dir is where a new session starts. Tmux = false gives a login shell.
	Session string `toml:"session"`
	Dir     string `toml:"dir"`
	Tmux    *bool  `toml:"tmux"`
}

// Path is where the configuration lives: $BOX_CONFIG, or box/config.toml in the
// user's configuration directory.
func Path(getenv func(string) string) (string, error) {
	if path := getenv("BOX_CONFIG"); path != "" {
		return path, nil
	}

	if dir := getenv("XDG_CONFIG_HOME"); dir != "" {
		return filepath.Join(dir, "box", "config.toml"), nil
	}

	home := getenv("HOME")
	if home == "" {
		return "", errors.New("HOME is not set")
	}

	return filepath.Join(home, ".config", "box", "config.toml"), nil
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

	meta, err := toml.Decode(text, &file)
	if err != nil {
		return nil, err
	}

	// A misspelt key would otherwise be a setting that silently does nothing.
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return nil, fmt.Errorf("unknown key %q", unknown[0].String())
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
		return "", errors.New(`several targets and no default: set default = "NAME"`)
	}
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
			return fmt.Errorf("default = %q: there is no such target", f.Default)
		}
	}

	return nil
}
