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

package config_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/danilrwx/box/internal/config"
)

const example = `
default = "vm"

[target.vm]
preset = "lima"
dir = "~/w"

[target.xeon]

[target.build]
host = "build.example.com"
user = "dev"
agent = true
ssh = ["-J", "jump"]
session = "main"
start = "wake build"

[target.cluster]
preset = "d8"
vm = "dev"
namespace = "danil"
user = "cloud"
agent = false
tmux = false
`

func TestMachine(t *testing.T) {
	file, err := config.Parse(example)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]config.Machine{
		"vm": {
			Name: "vm", Preset: "lima", Destination: "lima-default",
			SSHArgs: []string{"-F", "~/.lima/default/ssh.config"},
			Start:   "limactl list --format '{{.Status}}' default | grep -qx Running || limactl start default",
			Stop:    "limactl stop default",
			Session: "work", Dir: "~/w",
		},
		"xeon": {Name: "xeon", Preset: "ssh", Destination: "xeon", Multiplex: true, Session: "work"},
		"build": {
			Name: "build", Preset: "ssh", Destination: "dev@build.example.com", Multiplex: true,
			SSHArgs: []string{"-J", "jump", "-A"}, Start: "wake build", Session: "main",
		},
		"cluster": {
			Name: "cluster", Preset: "d8", Destination: "cloud@dev.danil", Multiplex: true,
			SSHArgs: []string{"-o", "ProxyCommand=d8 v port-forward --stdio=true %h %p", "-a"},
		},
	}

	if got := file.Names(); !reflect.DeepEqual(got, []string{"build", "cluster", "vm", "xeon"}) {
		t.Errorf("Names = %q", got)
	}

	for name, machine := range want {
		got, err := file.Machine(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)

			continue
		}

		if !reflect.DeepEqual(got, machine) {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, machine)
		}
	}
}

func TestAHostNeedsNoConfiguration(t *testing.T) {
	file, err := config.Parse("")
	if err != nil {
		t.Fatal(err)
	}

	for name, destination := range map[string]string{"xeon": "xeon", "dev@build.example.com": "dev@build.example.com"} {
		machine, err := file.Machine(name)
		if err != nil || machine.Destination != destination || machine.Session != "work" || !machine.Multiplex {
			t.Errorf("%s: %+v, %v", name, machine, err)
		}
	}

	// Nothing that ssh would read as an option or the shell as a command.
	for _, name := range []string{"-oProxyCommand=x", "a b", "a;b", ""} {
		if _, err := file.Machine(name); err == nil {
			t.Errorf("%q was taken for a host", name)
		}
	}
}

// With via, what reaches the machine runs on another target: this computer
// keeps only ssh.
func TestVia(t *testing.T) {
	file, err := config.Parse(`
[target.vm]
preset = "lima"

[target.jump]
host = "jump.example.com"

[target.cluster]
preset = "d8"
vm = "dev"
namespace = "danil"
user = "cloud"
agent = true
via = "vm"

[target.inner]
host = "10.0.0.5"
via = "jump"
`)
	if err != nil {
		t.Fatal(err)
	}

	cluster, err := file.Machine("cluster")
	if err != nil {
		t.Fatal(err)
	}

	wantArgs := []string{
		"-o", `ProxyCommand='ssh' '-F' "$HOME"/'.lima/default/ssh.config' 'lima-default' 'd8 v port-forward --stdio=true %h %p'`,
		"-A",
	}
	if !reflect.DeepEqual(cluster.SSHArgs, wantArgs) || cluster.Destination != "cloud@dev.danil" {
		t.Errorf("cluster: %q %q", cluster.Destination, cluster.SSHArgs)
	}

	// The VM in the middle is brought up before anything goes through it.
	if !strings.HasPrefix(cluster.Start, "limactl list") {
		t.Errorf("cluster starts with %q", cluster.Start)
	}

	inner, err := file.Machine("inner")
	if err != nil {
		t.Fatal(err)
	}

	wantArgs = []string{
		"-o", `ProxyCommand='ssh' '-o' 'ControlMaster=auto' '-o' 'ControlPath=~/.ssh/box-%%C' '-o' 'ControlPersist=10m' 'jump.example.com' -W %h:%p`,
	}
	if !reflect.DeepEqual(inner.SSHArgs, wantArgs) || inner.Start != "" {
		t.Errorf("inner: %q, start %q", inner.SSHArgs, inner.Start)
	}
}

func TestSync(t *testing.T) {
	file, err := config.Parse("[target.a]\nsync = ['~/.ssh/flint_config', '~/.ssh/id_ed25519-cert.pub']")
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("a")
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{".ssh/flint_config", ".ssh/id_ed25519-cert.pub"}; !reflect.DeepEqual(machine.Sync, want) {
		t.Errorf("Sync = %q", machine.Sync)
	}
}

func TestSecrets(t *testing.T) {
	file, err := config.Parse("[target.a.secrets]\n'~/.netrc' = 'pass show work/netrc'\n'~/.config/gh/token' = 'gopass show -o gh'")
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("a")
	if err != nil {
		t.Fatal(err)
	}

	want := []config.Secret{
		{Path: ".config/gh/token", Command: "gopass show -o gh"},
		{Path: ".netrc", Command: "pass show work/netrc"},
	}
	if !reflect.DeepEqual(machine.Secrets, want) {
		t.Errorf("Secrets = %+v", machine.Secrets)
	}
}

func TestDefaultName(t *testing.T) {
	tests := []struct {
		name, text, want, problem string
	}{
		{"named", example, "vm", ""},
		{"the only target", "[target.xeon]", "xeon", ""},
		{"nothing configured", "", "", "no targets"},
		{"several and no default", "[target.a]\n[target.b]", "", "no default"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file, err := config.Parse(tt.text)
			if err != nil {
				t.Fatal(err)
			}

			got, err := file.DefaultName()
			if got != tt.want || (err == nil) != (tt.problem == "") {
				t.Fatalf("DefaultName = %q, %v", got, err)
			}

			if err != nil && !strings.Contains(err.Error(), tt.problem) {
				t.Errorf("error %q does not mention %q", err, tt.problem)
			}
		})
	}
}

func TestParseRefuses(t *testing.T) {
	tests := []struct {
		name, text, problem string
	}{
		{"a misspelt key", "[target.a]\nhots = 'x'", `unknown key "target.a.hots"`},
		{"a command as a name", "[target.ls]", "box command"},
		{"an odd name", `[target."My Box"]`, "lower-case"},
		{"an unknown preset", "[target.a]\npreset = 'vbox'", `preset "vbox"`},
		{"a default that is not there", "default = 'b'\n[target.a]", "no such target"},
		{"d8 without a namespace", "[target.a]\npreset = 'd8'\nvm = 'dev'", "vm and namespace"},
		{"d8 names that would break the command", "[target.a]\npreset = 'd8'\nvm = 'a b'\nnamespace = 'n'", "vm and namespace"},
		{"lima with a host", "[target.a]\npreset = 'lima'\nhost = 'x'", "instance only"},
		{"ssh with an instance", "[target.a]\ninstance = 'x'", "lima and d8"},
		{"a session with spaces", "[target.a]\nsession = 'a b'", "session"},
		{"a session without tmux", "[target.a]\ntmux = false\nsession = 'a'", "need tmux"},
		{"sync outside the home", "[target.a]\nsync = ['/etc/passwd']", "under the home"},
		{"sync climbing out", "[target.a]\nsync = ['~/../x']", "under the home"},
		{"sync of the home itself", "[target.a]\nsync = ['~/']", "under the home"},
		{"a secret outside the home", "[target.a.secrets]\n'/etc/x' = 'pass show x'", "under the home"},
		{"a secret with no command", "[target.a.secrets]\n'~/.netrc' = ' '", "no command"},
		{"a file both synced and secret", "[target.a]\nsync = ['~/.netrc']\n[target.a.secrets]\n'~/.netrc' = 'pass show x'", "both in sync and in secrets"},
		{"via nowhere", "[target.a]\nvia = 'b'", "no such target"},
		{"via a chain", "[target.a]\nvia = 'b'\n[target.b]\nvia = 'c'\n[target.c]", "not a chain"},
		{"via for a local VM", "[target.a]\npreset = 'lima'\nvia = 'b'\n[target.b]", "ssh and d8 presets"},
		{"broken TOML", "[target.a", "toml"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := config.Parse(tt.text)
			if err == nil {
				t.Fatal("accepted")
			}

			if !strings.Contains(err.Error(), tt.problem) {
				t.Errorf("error %q does not mention %q", err, tt.problem)
			}
		})
	}
}

func TestPath(t *testing.T) {
	tests := []struct {
		env  map[string]string
		want string
	}{
		{map[string]string{"BOX_CONFIG": "/etc/box.toml", "HOME": "/home/d"}, "/etc/box.toml"},
		{map[string]string{"XDG_CONFIG_HOME": "/cfg", "HOME": "/home/d"}, filepath.Join("/cfg", "box", "config.toml")},
		{map[string]string{"HOME": "/home/d"}, filepath.Join("/home/d", ".config", "box", "config.toml")},
		{nil, ""},
	}

	for _, tt := range tests {
		got, err := config.Path(func(key string) string { return tt.env[key] })
		if got != tt.want || (err == nil) != (tt.want != "") {
			t.Errorf("Path(%v) = %q, %v", tt.env, got, err)
		}
	}
}

func TestLoad(t *testing.T) {
	if _, err := config.Load(filepath.Join(t.TempDir(), "missing.toml")); err == nil {
		t.Error("a missing file was accepted")
	}
}
