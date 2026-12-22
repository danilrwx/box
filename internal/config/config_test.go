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
default: vm

targets:
  vm:
    type: lima
    dir: ~/w

  server:

  build:
    host: build.example.com
    user: dev
    agent: true
    ssh: ["-J", "jump"]
    session: main

  cluster:
    type: d8
    vm: dev
    namespace: team
    user: cloud
    agent: false
    multiplexer: none
`

func TestMachine(t *testing.T) {
	file, err := config.Parse(example)
	if err != nil {
		t.Fatal(err)
	}

	want := map[string]config.Machine{
		"vm": {
			Name: "vm", Type: "lima", Label: "Lima instance default", Destination: "lima-default", Multiplex: true,
			SSHArgs:     []string{"-F", "~/.lima/default/ssh.config", "-a"},
			Up:          "limactl start default",
			Multiplexer: "auto", Session: "work", Dir: "~/w",
		},
		"server": {Name: "server", Type: "ssh", Label: "host server", Destination: "server", SSHArgs: []string{"-a"}, Multiplex: true, Multiplexer: "auto", Session: "work"},
		"build": {
			Name: "build", Type: "ssh", Label: "host build.example.com", Destination: "dev@build.example.com", Agent: true, Multiplex: true,
			SSHArgs: []string{"-J", "jump", "-A"}, Multiplexer: "auto", Session: "main",
		},
		"cluster": {
			Name: "cluster", Type: "d8", Label: "VM dev in namespace team", Destination: "cloud@dev.team", Multiplex: true,
			Reach:   "d8 v port-forward --stdio=true %h %p",
			SSHArgs: []string{"-o", "ProxyCommand=d8 v port-forward --stdio=true %h %p", "-a"}, Multiplexer: "none",
		},
	}

	if got := file.Names(); !reflect.DeepEqual(got, []string{"build", "cluster", "server", "vm"}) {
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

	for name, destination := range map[string]string{"server": "server", "dev@build.example.com": "dev@build.example.com"} {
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
targets:
  vm:
    type: lima
  jump:
    host: jump.example.com
  cluster:
    type: d8
    vm: dev
    namespace: team
    user: cloud
    agent: true
    via: vm
  inner:
    host: 10.0.0.5
    via: jump
`)
	if err != nil {
		t.Fatal(err)
	}

	cluster, err := file.Machine("cluster")
	if err != nil {
		t.Fatal(err)
	}

	wantArgs := []string{
		"-o", `ProxyCommand='ssh' '-o' 'ControlMaster=auto' '-o' 'ControlPath=~/.ssh/box+vm-%%C' '-o' 'ControlPersist=10m' '-F' "$HOME"/'.lima/default/ssh.config' '-a' 'lima-default' 'd8 v port-forward --stdio=true %h %p'`,
		"-A",
	}
	if !reflect.DeepEqual(cluster.SSHArgs, wantArgs) || cluster.Destination != "cloud@dev.team" {
		t.Errorf("cluster: %q %q", cluster.Destination, cluster.SSHArgs)
	}

	// Nothing is brought up, the VM in the middle neither; what brings a machine
	// up is only ever said, and of a VM in a cluster box has nothing to say.
	if cluster.Up != "" {
		t.Errorf("cluster is brought up with %q", cluster.Up)
	}

	inner, err := file.Machine("inner")
	if err != nil {
		t.Fatal(err)
	}

	wantArgs = []string{
		"-o", `ProxyCommand='ssh' '-o' 'ControlMaster=auto' '-o' 'ControlPath=~/.ssh/box+jump-%%C' '-o' 'ControlPersist=10m' '-a' 'jump.example.com' -W %h:%p`, "-a",
	}
	if !reflect.DeepEqual(inner.SSHArgs, wantArgs) {
		t.Errorf("inner: %q", inner.SSHArgs)
	}
}

// The cluster credentials on the machine in the middle are root's: the command
// there runs under sudo, and box itself stands in front to hand the password in.
func TestViaWithSudo(t *testing.T) {
	file, err := config.Parse(`
targets:
  master-0:
    host: master.example.com
    sudo: true
    sudo_password: pass show sudo
  dev:
    type: d8
    vm: dev-vm
    namespace: team
    via: master-0
  inner:
    host: 10.0.0.5
    via: master-0
`)
	if err != nil {
		t.Fatal(err)
	}

	dev, err := file.Machine("dev")
	if err != nil {
		t.Fatal(err)
	}

	proxy := dev.SSHArgs[1]
	for _, want := range []string{
		`ProxyCommand="${BOX_EXE:-box}" _proxy 'ssh' `,
		`'-a' 'master.example.com' `,
		`if ! sudo -n true 2>/dev/null; then printf \"%%s\\n\" \"\$p\" | sudo -S -p \"\" -v 2>/dev/null || `,
		`{ echo \"sudo did not accept the password\" >&2; exit 1; }; fi; `,
		`sudo -n -i d8 v port-forward --stdio=true %h %p"`,
	} {
		if !strings.Contains(proxy, want) {
			t.Errorf("the ProxyCommand has no %s:\n%s", want, proxy)
		}
	}

	if dev.Sudo == nil || dev.Sudo.On.Name != "master-0" || dev.Sudo.PasswordCommand != "pass show sudo" {
		t.Errorf("Sudo = %+v", dev.Sudo)
	}

	// A plain jump through the same machine needs no rights there.
	inner, err := file.Machine("inner")
	if err != nil {
		t.Fatal(err)
	}

	if inner.Sudo != nil || strings.Contains(inner.SSHArgs[1], "sudo") {
		t.Errorf("a jump was put under sudo: %q", inner.SSHArgs)
	}
}

// A kubeconfig with several clusters, or with no current one, needs the
// context said out loud.
func TestD8Context(t *testing.T) {
	file, err := config.Parse("targets: {vm: {type: d8, vm: dev, namespace: team, context: staging.example}}")
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("vm")
	if err != nil {
		t.Fatal(err)
	}

	want := "d8 v port-forward --stdio=true %h %p --context staging.example"
	if machine.Reach != want || machine.SSHArgs[1] != "ProxyCommand="+want {
		t.Errorf("Reach = %q, SSHArgs = %q", machine.Reach, machine.SSHArgs)
	}

	if _, err := config.Parse("targets: {vm: {type: d8, vm: dev, namespace: team, context: 'a; b'}}"); err == nil {
		t.Error("a context that would break the command was accepted")
	}
}

// Podman is Docker with another program's name.
func TestPodman(t *testing.T) {
	file, err := config.Parse("targets: {api: {type: podman, container: api, user: dev}}")
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("api")
	if err != nil {
		t.Fatal(err)
	}

	if machine.Reach != "podman exec -i api /usr/sbin/sshd -i -e -o LogLevel=ERROR" || machine.Destination != "dev@api.podman" ||
		machine.Up != "podman start api" || machine.Label != "container api" {
		t.Errorf("%+v", machine)
	}
}

func TestSync(t *testing.T) {
	file, err := config.Parse(`
targets:
  a:
    sync:
      - ~/.ssh/id_ed25519-cert.pub
      - from: ~/.ssh/work_hosts
        to: ~/.ssh/config.d/work
      - from: ~/.ssh/same
`)
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("a")
	if err != nil {
		t.Fatal(err)
	}

	want := []config.SyncFile{
		{Here: ".ssh/id_ed25519-cert.pub", There: ".ssh/id_ed25519-cert.pub"},
		{Here: ".ssh/work_hosts", There: ".ssh/config.d/work"},
		{Here: ".ssh/same", There: ".ssh/same"},
	}
	if !reflect.DeepEqual(machine.Sync, want) {
		t.Errorf("Sync = %+v", machine.Sync)
	}
}

func TestEnv(t *testing.T) {
	file, err := config.Parse(`
targets:
  a:
    env:
      - name: LOOP_SERVER
        value: https://chat.example.org
      - name: PORT
        value: 8080
      - name: EMPTY
        value: ""
      - name: LOOP_TOKEN
        command: pass show work/loop
`)
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("a")
	if err != nil {
		t.Fatal(err)
	}

	want := []config.Variable{
		{Name: "LOOP_SERVER", Value: "https://chat.example.org"},
		{Name: "PORT", Value: "8080"},
		{Name: "EMPTY"},
		{Name: "LOOP_TOKEN", Command: "pass show work/loop"},
	}
	if !reflect.DeepEqual(machine.Env, want) {
		t.Errorf("Env = %+v", machine.Env)
	}
}

func TestOnSilence(t *testing.T) {
	for text, want := range map[string]bool{
		"targets: {a: }":                    false,
		"targets: {a: {on_silence: clear}}": false,
		"targets: {a: {on_silence: keep}}":  true,
	} {
		file, err := config.Parse(text)
		if err != nil {
			t.Fatal(err)
		}

		machine, err := file.Machine("a")
		if err != nil {
			t.Fatal(err)
		}

		if machine.KeepOnSilence != want {
			t.Errorf("%s: KeepOnSilence = %v", text, machine.KeepOnSilence)
		}
	}
}

func TestWithDefault(t *testing.T) {
	for _, test := range []struct{ name, text, want string }{
		{"a line that is there", "default: a\ntargets: {a: , b: }\n", "default: b\ntargets: {a: , b: }\n"},
		{"with a comment", "default: a  # home\ntargets: {a: , b: }\n", "default: b  # home\ntargets: {a: , b: }\n"},
		{"no line yet", "# mine\ntargets:\n  a:\n  b:\n", "default: b\n\n# mine\ntargets:\n  a:\n  b:\n"},
		{"the same word deeper in", "targets:\n  a:\n  b:\n    dir: ~/default\n", "default: b\n\ntargets:\n  a:\n  b:\n    dir: ~/default\n"},
	} {
		got, err := config.WithDefault(test.text, "b")
		if err != nil || got != test.want {
			t.Errorf("%s: %q, %v", test.name, got, err)
		}
	}

	for _, text := range []string{"targets: {a: }\n", "", "targets: [broken\n"} {
		if got, err := config.WithDefault(text, "b"); err == nil {
			t.Errorf("%q gave %q", text, got)
		}
	}
}

func TestSecrets(t *testing.T) {
	file, err := config.Parse(`
targets:
  a:
    secrets:
      - path: ~/.netrc
        command: pass show work/netrc
      - path: ~/.config/gh/token
        command: gopass show -o gh
`)
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("a")
	if err != nil {
		t.Fatal(err)
	}

	want := []config.Secret{
		{Path: ".netrc", Command: "pass show work/netrc"},
		{Path: ".config/gh/token", Command: "gopass show -o gh"},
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
		{"the only target", "targets: {server: }", "server", ""},
		{"nothing configured", "", "", "no targets"},
		{"several and no default", "targets: {a: , b: }", "", "no default"},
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
		{"a misspelt key", "targets: {a: {hots: x}}", `line 1: unknown key "hots"`},
		{"a command as a name", "targets: {ls: }", "box command"},
		{"an odd name", "targets: {My Box: }", "lower-case"},
		{"an unknown preset", "targets: {a: {type: vbox}}", `type "vbox"`},
		{"a default that is not there", "default: b\ntargets: {a: }", "no such target"},
		{"d8 without a namespace", "targets: {a: {type: d8, vm: dev}}", "vm and namespace"},
		{"d8 names that would break the command", "targets: {a: {type: d8, vm: a b, namespace: n}}", "vm and namespace"},
		{"lima with a host", "targets: {a: {type: lima, host: x}}", "instance only"},
		{"ssh with an instance", "targets: {a: {instance: x}}", "belong to other types"},
		{"a session with spaces", "targets: {a: {session: a b}}", "session"},
		{"a session where nothing holds one", "targets: {a: {multiplexer: none, session: a}}", "no sessions to name"},
		{"a multiplexer box does not know", "targets: {a: {multiplexer: screen}}", "or attach for another"},
		{"a multiplexer and a command of one's own", "targets: {a: {multiplexer: tmux, attach: zellij}}", "give one of them"},
		{"the old word for multiplexer", "targets: {a: {tmux: false}}", `unknown key "tmux": it is called "multiplexer" now`},
		{"sync outside the home", "targets: {a: {sync: [/etc/passwd]}}", "under the home"},
		{"sync climbing out", "targets: {a: {sync: [~/../x]}}", "under the home"},
		{"sync of the home itself", "targets: {a: {sync: [~/]}}", "under the home"},
		{"sync to a place outside the home", "targets: {a: {sync: [{from: ~/x, to: /etc/x}]}}", "under the home"},
		{"sync entry that is a list", "targets: {a: {sync: [[~/a, ~/b]]}}", "yaml"},
		{"sync entry in the old spelling", "targets: {a: {sync: [{~/a: ~/b}]}}", "unknown key"},
		{"sync entry with only a destination", "targets: {a: {sync: [{to: ~/b}]}}", `"from"`},
		{"sync entry with a misspelt field", "targets: {a: {sync: [{from: ~/a, too: ~/b}]}}", `unknown key "too"`},
		{"the old word for type", "targets: {a: {preset: lima}}", `unknown key "preset": it is called "type" now`},
		{"a secret outside the home", "targets: {a: {secrets: [{path: /etc/x, command: pass show x}]}}", "under the home"},
		{"a secret with no command", "targets: {a: {secrets: [{path: ~/.netrc}]}}", "no command"},
		{"a secret listed twice", "targets: {a: {secrets: [{path: ~/.netrc, command: a}, {path: ~/.netrc, command: b}]}}", "listed twice"},
		{"a secret with a misspelt field", "targets: {a: {secrets: [{path: ~/.netrc, cmd: a}]}}", `unknown key "cmd"`},
		{"a file both synced and secret", "targets: {a: {sync: [~/.netrc], secrets: [{path: ~/.netrc, command: pass show x}]}}", "both in sync and in secrets"},
		{"a variable with a name no shell takes", "targets: {a: {env: [{name: MY-VAR, value: x}]}}", "a name is letters"},
		{"a variable with no name", "targets: {a: {env: [{value: x}]}}", "a name is letters"},
		{"a variable with nothing to be", "targets: {a: {env: [{name: A}]}}", "value, or command"},
		{"a variable with a value and a command", "targets: {a: {env: [{name: A, value: x, command: y}]}}", "value, or command"},
		{"a variable listed twice", "targets: {a: {env: [{name: A, value: x}, {name: A, value: y}]}}", "listed twice"},
		{"a variable in the short spelling", "targets: {a: {env: [{A: x}]}}", `unknown key "A"`},
		{"a word for silence that box does not know", "targets: {a: {on_silence: forget}}", `use "clear" or "keep"`},
		{"via nowhere", "targets: {a: {via: b}}", "no such target"},
		{"via a chain", "targets: {a: {via: b}, b: {via: c}, c: }", "not a chain"},
		{"via for a local VM", "targets: {a: {type: lima, via: b}, b: }", "via does not work for the lima type"},
		{"docker without a container", "targets: {a: {type: docker}}", "needs container"},
		{"docker with a host", "targets: {a: {type: docker, container: c, host: h}}", "container and user"},
		{"a port where there is no address", "targets: {a: {type: docker, container: c, port: 22}}", "port is for a host"},
		{"a port that is not one", "targets: {a: {port: 70000}}", "not a port"},
		{"k8s without a pod", "targets: {a: {type: k8s, namespace: n}}", "needs pod"},
		{"a pod name that would break the command", "targets: {a: {type: k8s, pod: 'a; b'}}", "needs pod"},
		{"a namespace that would break the command", "targets: {a: {type: k8s, pod: p, namespace: 'n; rm'}}", "not a name kubectl would take"},
		{"broken YAML", "targets: {a: ", "yaml"},
		{"a list where targets go", "targets: [a, b]", "line 1: a list does not belong here"},
		{"a word where a list goes", "targets: {a: {sync: yes}}", "does not belong here"},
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
		{map[string]string{"BOX_CONFIG": "/etc/box.yaml", "HOME": "/home/d"}, "/etc/box.yaml"},
		{map[string]string{"XDG_CONFIG_HOME": "/cfg", "HOME": "/home/d"}, filepath.Join("/cfg", "box", "config.yaml")},
		{map[string]string{"HOME": "/home/d"}, filepath.Join("/home/d", ".config", "box", "config.yaml")},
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
	if _, err := config.Load(filepath.Join(t.TempDir(), "missing.yaml")); err == nil {
		t.Error("a missing file was accepted")
	}
}

func TestASharedFolderIsUnderTheHomeOnBothSides(t *testing.T) {
	file, err := config.Parse("targets:\n  a: {share: ~/exchange}\n  b: {share: {from: ~/out, to: ~/in/box}}\n  c:\n")
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]*config.SyncFile{"a": {Here: "exchange", There: "exchange"}, "b": {Here: "out", There: "in/box"}, "c": nil} {
		machine, err := file.Machine(name)
		if err != nil {
			t.Fatal(err)
		}

		if got := machine.Share; (got == nil) != (want == nil) || got != nil && *got != *want {
			t.Errorf("%s: %+v, want %+v", name, got, want)
		}
	}

	for _, bad := range []string{"/tmp/exchange", "~/", "~/../up", "exchange"} {
		file, err := config.Parse("targets: {a: {share: " + bad + "}}")
		if err == nil {
			_, err = file.Machine("a")
		}

		if err == nil {
			t.Errorf("share %q was taken", bad)
		}
	}
}

func TestDropIsOffUnlessAsked(t *testing.T) {
	file, err := config.Parse("targets:\n  quiet: {}\n  loud: {drop: true}\n")
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]bool{"quiet": false, "loud": true} {
		machine, err := file.Machine(name)
		if err != nil {
			t.Fatal(err)
		}

		if machine.Drop != want {
			t.Errorf("%s: drop = %v, want %v", name, machine.Drop, want)
		}
	}
}

func TestPortsAreANumberOrHereAndThere(t *testing.T) {
	file, err := config.Parse("targets: {a: {ports: [3000, \"8080:80\"]}}")
	if err != nil {
		t.Fatal(err)
	}

	machine, err := file.Machine("a")
	if err != nil {
		t.Fatal(err)
	}

	if want := []config.Port{{Here: 3000, There: 3000}, {Here: 8080, There: 80}}; !reflect.DeepEqual(machine.Ports, want) {
		t.Errorf("ports %+v", machine.Ports)
	}

	for _, bad := range []string{"[80]", "[0]", "[70000]", "[\"3000:0\"]", "[web]", "[3000, 3000]", "[\"3000:80\", \"3000:81\"]", "[[1, 2]]"} {
		file, err := config.Parse("targets: {a: {ports: " + bad + "}}")
		if err == nil {
			_, err = file.Machine("a")
		}

		if err == nil {
			t.Errorf("ports %s were taken", bad)
		}
	}
}

// box leads to machines and does not bring them up or down. The keys of an
// earlier box that did are refused by name, not passed over in silence.
func TestStartAndStopAreGone(t *testing.T) {
	for _, key := range []string{"start: wake build", "stop: sleep build"} {
		file, err := config.Parse("targets:\n  build:\n    host: build.example.com\n    " + key + "\n")
		if err == nil {
			_, err = file.Machine("build")
		}

		if err == nil || !strings.Contains(err.Error(), "no longer starts or stops machines") {
			t.Errorf("%s: %v", key, err)
		}
	}
}
