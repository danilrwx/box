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
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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

	// Reach is the command that gets a byte stream to the machine's SSH server
	// when it has no address of its own: "d8 v port-forward ...", "docker exec
	// -i NAME sshd -i". It is this machine's ProxyCommand, here or, with via, on
	// another machine. A host that ssh can address has none.
	Reach string

	// Multiplex says box keeps one shared connection to the machine itself.
	// Lima already does, in its own ssh configuration.
	Multiplex bool

	Start string
	Stop  string
	// StartApart says the start command is run apart from the terminal: what it
	// leaves running must not die with the window box was started in.
	StartApart bool

	// Multiplexer is what holds the session: Auto, "tmux", "zellij", "herdr",
	// None, or Custom with its command in Attach. Session is the name a bare
	// "box TARGET" uses, empty where sessions have no names.
	Multiplexer string
	Attach      string
	Session     string
	Dir         string

	// Images says programs on the machine may ask for the clipboard's image.
	Images bool
	// Notifications says programs on the machine may show notifications here.
	Notifications bool
	// Open says programs on the machine may open web addresses and media
	// files on this computer.
	Open bool

	// Sudo is set when reaching this machine runs a command under sudo on
	// another one: that machine, and how to learn the password there.
	Sudo *Sudo

	// Sync are the files to keep in step.
	Sync []SyncFile
	// Share is the folder kept the same both ways; nil when there is none.
	Share *SyncFile
	// Ports are the machine's ports brought to this computer's localhost.
	Ports []Port
	// Secrets are held in the order they are written.
	Secrets []Secret
	// Env are the variables box-env gives a program, in the order written.
	Env []Variable
	// KeepOnSilence leaves the secrets and the variables on the machine while
	// the connection is silent.
	KeepOnSilence bool
}

// Sudo is where a password may be needed on the way to a machine.
type Sudo struct {
	// On is the machine in the middle.
	On Machine
	// PasswordCommand prints the password on this computer; empty to ask.
	PasswordCommand string
}

// ControlName is the file name of a target's shared connection in ~/.ssh. The
// target's name is part of it: ssh's own %C knows the address and the user but
// not the way there, and two targets that reach one machine by different ways
// would otherwise share a connection, the second silently taking the first's
// way.
func ControlName(target string) string {
	return "box-" + target + "-%C"
}

// SudoPasswordEnv carries the password from box to the ProxyCommand that ssh
// runs, which is box again (ExeEnv says where it is): one line on the way to
// sudo's standard input.
const (
	SudoPasswordEnv = "BOX_SUDO_PASSWORD"
	ExeEnv          = "BOX_EXE"
)

// SyncFile is a file under the home here and where it goes under the home
// Port is a port of the machine and the port of this computer it answers on.
type Port struct {
	Here, There int
}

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

// Variable is an environment variable for the time of a session: its Value, or
// the Command run on this computer for it.
type Variable struct {
	Name, Value, Command string
}

var (
	// What a shell takes as the name of a variable.
	variableRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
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

// underSudo runs a command as root on the machine in the middle, over a pipe
// that is about to carry an SSH connection. The first line of input is the
// password, always sent and used only if sudo asks: it is given to "sudo -v",
// which remembers it for this shell, and the command then starts with the pipe
// untouched. A password sudo refuses ends the whole thing at once.
//
// The command runs as "sudo -i" does it: with root's own home and PATH, which
// is where a cluster master keeps its kubeconfig and its tools.
// %%: this text goes through a ProxyCommand, where ssh reads single percent
// signs itself.
const underSudo = `exec sh -c "IFS= read -r p; if ! sudo -n true 2>/dev/null; then ` +
	`printf \"%%%%s\\n\" \"\$p\" | sudo -S -p \"\" -v 2>/dev/null || ` +
	`{ echo \"sudo did not accept the password\" >&2; exit 1; }; fi; sudo -n -i %[1]s"`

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

	// A jump needs no rights on the machine in the middle; a command there may.
	sudo := through.Sudo && m.Reach != ""

	var remote string

	switch {
	case m.Type == "lima":
		return errors.New("via does not work for the lima type")
	case m.Reach == "":
		remote = reachHost
	case sudo:
		remote = shell.Quote(fmt.Sprintf(underSudo, m.Reach))
	default:
		remote = shell.Quote(m.Reach)
	}

	words := []string{"ssh"}

	if hop.Multiplex {
		// %%C: this line is a ProxyCommand, where ssh reads % itself first.
		// The same socket as the hop's own sessions use: one login there for both.
		words = append(words, "-o", "ControlMaster=auto",
			"-o", "ControlPath=~/.ssh/"+strings.ReplaceAll(ControlName(hop.Name), "%", "%%"), "-o", "ControlPersist=10m")
	}

	// The machine in the middle only passes us on: it never gets our agent,
	// whatever its own settings say.
	words = append(words, hop.SSHArgs...)
	words = append(words, "-a", hop.Destination)

	proxy := "ProxyCommand=" + shell.Join(words) + " " + remote

	if sudo {
		// The password goes first down the same pipe as the connection itself;
		// "box _proxy" sends it and then steps aside.
		proxy = `ProxyCommand="${` + ExeEnv + `:-box}" _proxy ` + shell.Join(words) + " " + remote
		m.Sudo = &Sudo{On: hop, PasswordCommand: through.SudoPassword}
	}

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

	// A container's docker is on that machine too. Under sudo it is left alone:
	// starting it is not worth a second password.
	if m.Type == "docker" || m.Type == "podman" {
		for _, line := range []*string{&m.Start, &m.Stop} {
			switch {
			case !strings.HasPrefix(*line, m.Type+" "):
			case sudo:
				*line = ""
			default:
				*line = shell.Join(append(append(append([]string{"ssh"}, hop.SSHArgs...), "-a", hop.Destination), *line))
			}
		}
	}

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
	case "docker", "podman":
		err = t.docker(&machine, kind)
	case "k8s":
		err = t.k8s(&machine)
	default:
		err = fmt.Errorf(`type %q: use "ssh", "lima", "d8", "docker", "podman" or "k8s"`, kind)
	}

	if err == nil && kind != "ssh" && t.Port != 0 {
		err = errors.New("port is for a host with an address; this type is reached another way")
	}

	if err != nil {
		return Machine{}, err
	}

	return t.finish(machine)
}

// ssh: any host ssh can reach, by its own configuration.
func (t Target) ssh(m *Machine) error {
	if t.Instance != "" || t.VM != "" || t.Namespace != "" || t.Container != "" || t.Pod != "" || t.Context != "" {
		return errors.New("instance, vm, namespace, container and pod belong to other types")
	}

	m.Destination = t.Host
	if m.Destination == "" {
		m.Destination = m.Name
	}

	m.Label = "host " + m.Destination

	if t.Port != 0 {
		if t.Port < 1 || t.Port > 65535 {
			return fmt.Errorf("port %d is not a port", t.Port)
		}

		m.SSHArgs = append(m.SSHArgs, "-p", strconv.Itoa(t.Port))
		m.Label += fmt.Sprintf(" port %d", t.Port)
	}

	return nil
}

// lima: a VM on this computer. Lima writes an ssh configuration per instance,
// with its own shared connection.
func (t Target) lima(m *Machine) error {
	if t.Host != "" || t.User != "" || t.VM != "" || t.Namespace != "" || t.Container != "" || t.Pod != "" || t.Context != "" {
		return errors.New("the lima type takes instance only")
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
	// limactl leaves the VM's own process behind, and with the vz driver that
	// process is the VM.
	m.StartApart = true
	m.Stop = "limactl stop " + instance

	return nil
}

// d8: a VM in Deckhouse Virtualization, reached through the Kubernetes API the
// way "d8 v ssh" does it.
func (t Target) d8(m *Machine) error {
	if t.Host != "" || t.Instance != "" || t.Container != "" || t.Pod != "" {
		return errors.New("the d8 type takes vm, namespace, context and user")
	}

	if !wordRE.MatchString(t.VM) || !wordRE.MatchString(t.Namespace) {
		return errors.New("the d8 type needs vm and namespace")
	}

	m.Destination = t.VM + "." + t.Namespace
	m.Label = "VM " + t.VM + " in namespace " + t.Namespace
	m.Reach = reachD8

	// Without a context d8 takes the kubeconfig's current one, which may not be set.
	if t.Context != "" {
		if !wordRE.MatchString(t.Context) {
			return fmt.Errorf("context %q is not a name d8 would take", t.Context)
		}

		m.Reach += " --context " + t.Context
	}

	m.SSHArgs = []string{"-o", "ProxyCommand=" + m.Reach}

	return nil
}

// sshd is the SSH server run for one connection, on a stream instead of a
// port. The image has to have it installed; nothing has to be running.
//
// -e: it logs to its standard error, which comes back to the terminal, and at
// this level only when something is wrong. Left to log to syslog, as -i alone
// does, it dies right after the banner under kubectl exec.
const sshd = "/usr/sbin/sshd -i -e -o LogLevel=ERROR"

// A container's host key changes every time the container is made again, and
// the way to it (the docker socket, the cluster's API) already says whose it
// is. So it is not checked or remembered, as Lima does for its VMs.
var unpinned = []string{
	"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "LogLevel=ERROR",
}

// docker: a container with an SSH server in its image and your key in its
// authorized_keys. docker exec carries the connection, so no port is published.
//
// Podman is the same with its own program: tool is "docker" or "podman".
func (t Target) docker(m *Machine, tool string) error {
	if t.Host != "" || t.Instance != "" || t.VM != "" || t.Namespace != "" || t.Pod != "" || t.Context != "" {
		return fmt.Errorf("the %s type takes container and user", tool)
	}

	if !wordRE.MatchString(t.Container) {
		return fmt.Errorf("the %s type needs container", tool)
	}

	m.Destination = t.Container + "." + tool
	m.Reach = tool + " exec -i " + t.Container + " " + sshd
	m.SSHArgs = append([]string{"-o", "ProxyCommand=" + m.Reach}, unpinned...)
	m.Label = "container " + t.Container
	m.Start = tool + " start " + t.Container + " >/dev/null"
	m.Stop = tool + " stop " + t.Container + " >/dev/null"

	return nil
}

// k8s: a pod with an SSH server in its image, reached through kubectl exec.
func (t Target) k8s(m *Machine) error {
	if t.Host != "" || t.Instance != "" || t.VM != "" {
		return errors.New("the k8s type takes pod, namespace, container, context and user")
	}

	if !wordRE.MatchString(t.Pod) {
		return errors.New("the k8s type needs pod")
	}

	kubectl := "kubectl"
	m.Destination = t.Pod
	m.Label = "pod " + t.Pod

	for _, name := range []string{t.Context, t.Namespace, t.Container} {
		if name != "" && !wordRE.MatchString(name) {
			return fmt.Errorf("%q is not a name kubectl would take", name)
		}
	}

	if t.Context != "" {
		kubectl += " --context " + t.Context
	}

	if t.Namespace != "" {
		kubectl += " -n " + t.Namespace
		m.Destination += "." + t.Namespace
		m.Label += " in namespace " + t.Namespace
	}

	kubectl += " exec -i " + t.Pod
	if t.Container != "" {
		kubectl += " -c " + t.Container
	}

	m.Destination += ".k8s"
	m.Reach = kubectl + " -- " + sshd
	m.SSHArgs = append([]string{"-o", "ProxyCommand=" + m.Reach}, unpinned...)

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
		here, err := underHome("sync", entry.From)
		if err != nil {
			return Machine{}, err
		}

		there, err := underHome("sync", entry.To)
		if err != nil {
			return Machine{}, err
		}

		m.Sync = append(m.Sync, SyncFile{Here: here, There: there})
	}

	for _, entry := range t.Ports {
		// Below 1024 this computer gives a port to root alone.
		if entry.Here < 1024 || entry.Here > 65535 || entry.There < 1 || entry.There > 65535 {
			return Machine{}, fmt.Errorf("port %d:%d: a port here is from 1024 to 65535, one on the machine from 1 to 65535", entry.Here, entry.There)
		}

		if slices.ContainsFunc(m.Ports, func(p Port) bool { return p.Here == entry.Here }) {
			return Machine{}, fmt.Errorf("port %d is listed twice", entry.Here)
		}

		m.Ports = append(m.Ports, Port(entry))
	}

	if t.Share != nil {
		here, err := underHome("share", t.Share.From)
		if err != nil {
			return Machine{}, err
		}

		there, err := underHome("share", t.Share.To)
		if err != nil {
			return Machine{}, err
		}

		m.Share = &SyncFile{Here: here, There: there}
	}

	for _, entry := range t.Secrets {
		rel, err := underHome("secrets", entry.Path)
		if err != nil {
			return Machine{}, err
		}

		if slices.ContainsFunc(m.Sync, func(f SyncFile) bool { return f.There == rel }) {
			return Machine{}, fmt.Errorf("%q is both in sync and in secrets", entry.Path)
		}

		if slices.ContainsFunc(m.Secrets, func(s Secret) bool { return s.Path == rel }) {
			return Machine{}, fmt.Errorf("secrets %q: listed twice", entry.Path)
		}

		if strings.TrimSpace(entry.Command) == "" {
			return Machine{}, fmt.Errorf("secrets %q: no command to get it with", entry.Path)
		}

		m.Secrets = append(m.Secrets, Secret{Path: rel, Command: entry.Command})
	}

	for _, entry := range t.Env {
		variable := Variable{Name: entry.Name, Command: entry.Command}

		switch {
		case !variableRE.MatchString(entry.Name):
			return Machine{}, fmt.Errorf("env %q: a name is letters, digits and _, not starting with a digit", entry.Name)
		case slices.ContainsFunc(m.Env, func(v Variable) bool { return v.Name == entry.Name }):
			return Machine{}, fmt.Errorf("env %s: listed twice", entry.Name)
		case (entry.Value != nil) == (strings.TrimSpace(entry.Command) != ""):
			return Machine{}, fmt.Errorf("env %s: give value, or command to get it with", entry.Name)
		case entry.Value != nil:
			variable.Value = *entry.Value
		}

		m.Env = append(m.Env, variable)
	}

	switch t.OnSilence {
	case "", "clear":
	case "keep":
		m.KeepOnSilence = true
	default:
		return Machine{}, fmt.Errorf(`on_silence %q: use "clear" or "keep"`, t.OnSilence)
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

	m.Dir = t.Dir
	m.Images = t.Images == nil || *t.Images
	m.Notifications = t.Notifications == nil || *t.Notifications
	m.Open = t.Open

	switch {
	case t.Attach != "" && t.Multiplexer != "":
		return Machine{}, errors.New("attach is a command of your own; multiplexer names a known one: give one of them")
	case t.Attach != "":
		m.Multiplexer, m.Attach = Custom, t.Attach
	case t.Multiplexer == "":
		m.Multiplexer = Auto
	case slices.Contains([]string{"tmux", "zellij", "herdr", None}, t.Multiplexer):
		m.Multiplexer = t.Multiplexer
	default:
		return Machine{}, fmt.Errorf(`multiplexer %q: use "tmux", "zellij", "herdr" or "none", or attach for another`, t.Multiplexer)
	}

	// Where sessions have names, a bare "box TARGET" needs one.
	if m.Named() {
		m.Session = t.Session
		if m.Session == "" {
			m.Session = "work"
		}

		if !sessionRE.MatchString(m.Session) {
			return Machine{}, fmt.Errorf("session %q: letters, digits, - and _", m.Session)
		}
	} else if t.Session != "" {
		return Machine{}, fmt.Errorf("session: with %s there are no sessions to name", m.Multiplexer)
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

// What a Machine's Multiplexer may be besides a name.
const (
	Auto   = "auto"   // tmux if the machine has it, otherwise a shell
	None   = "none"   // a login shell
	Custom = "custom" // the command in Attach
)

// Named reports whether sessions have names here: "box TARGET api" makes sense.
// A shell has no sessions, and herdr keeps one of its own.
func (m Machine) Named() bool {
	switch m.Multiplexer {
	case None, "herdr":
		return false
	case Custom:
		return strings.Contains(m.Attach, "{session}")
	default:
		return true
	}
}

// ValidSession reports whether name can be a tmux session name here.
func ValidSession(name string) bool { return sessionRE.MatchString(name) }
