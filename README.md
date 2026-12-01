<div align="center">

<img src="docs/img/logo.svg" width="96" alt="box">

# One command to the machine you work on.

A VM on this computer, a server under the desk, a VM in a cluster, a container:
`box` takes you to your session there, and what you copy on the machine lands on your own
clipboard. In any terminal.

[![ci](https://github.com/danilrwx/box/actions/workflows/ci.yml/badge.svg)](https://github.com/danilrwx/box/actions/workflows/ci.yml)
[![go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![license](https://img.shields.io/badge/license-Apache%202.0-blue)](LICENSE)
[![release](https://img.shields.io/github/v/release/danilrwx/box?label=release)](https://github.com/danilrwx/box/releases/latest)

[Why](#why) · [Quick start](#quick-start) · [Targets](#targets) · [The clipboard](#the-clipboard) · [Screenshots](#screenshots) · [What is next](#what-is-next) · [Commands](#commands)

</div>

```console
$ box server
```

That is the whole interface. No configuration is needed for a host that ssh
already knows.

<p align="center">
  <img src="docs/img/overview.svg" width="860" alt="One computer in front, any machine behind, one connection between them">
</p>

## Why

Heavy work moved off the laptop: builds, clusters, coding agents that run for
hours. The machine got better and the desk got worse. You copy a line in Vim and
it is not in your clipboard. The agent says "copied" and nothing arrived. The
connection drops and the key is asked for again.

`box` is the thin layer that makes the machine feel local again. It does not
create machines and does not set them up. It gets you in and keeps the small
things working.

- **One command, one session.** `box` attaches to your tmux session on the
  machine, creating it the first time. Close the laptop; the work stays.
- **The clipboard comes home.** Yank in Vim, copy in tmux, `/copy` in Claude
  Code: the text is on your computer's clipboard. It works in terminals that
  never supported it, Terminal.app included.
- **The key is asked for once.** One connection per machine is kept and shared,
  so a second window does not mean a second confirmation.
- **It is still your ssh.** `box` runs the system `ssh`: your `~/.ssh/config`,
  jump hosts, agent and hardware keys work as they always did.
- **Any machine.** A host, a Lima VM that is started when you ask for it, a VM in
  Deckhouse Virtualization. Another kind is three lines of YAML.

## Quick start

```sh
curl -fsSL https://raw.githubusercontent.com/danilrwx/box/master/install.sh | sh
```

The script downloads the release for your system, checks it against the
release's checksums and puts `box` in `~/.local/bin`. Or build it:

```sh
go install github.com/danilrwx/box/cmd/box@latest
```

Then go somewhere:

```console
$ box server          # a host from ~/.ssh/config: nothing to configure
$ box server api      # a second session on the same machine
```

The machine needs `tmux`. The client runs on macOS, Linux and OpenBSD.

## Targets

Machines you return to get a name in `~/.config/box/config.yaml`:

```yaml
default: vm

targets:
  vm:                    # a Lima VM on this computer, started if it is not running
    type: lima
    instance: default    # which Lima VM
    dir: ~/w

  server:                # a host; its name is all ssh needs

  build:
    host: build.example.com
    user: dev
    agent: true          # forward the SSH agent
    ssh: ["-J", "jump"]  # anything else ssh should hear

  cluster:               # a VM in Deckhouse Virtualization
    type: d8
    vm: dev
    namespace: team
    user: cloud
```

```console
$ box                    # the default target
$ box ls
  TARGET   TYPE  MACHINE
  build    ssh   host build.example.com
  cluster  d8    VM dev in namespace team
  server   ssh   host server
* vm       lima  Lima instance default
```

| Key | What it does |
|---|---|
| `type` | what kind of machine: `ssh` (the default) for a host, `lima` for a Lima VM on this computer, `d8` for a VM in Deckhouse Virtualization, `docker` or `podman` for a container, `k8s` for a pod |
| `host`, `user`, `port` | where ssh goes; `host` defaults to the target's name |
| `instance` | which Lima VM, by its name in `limactl list`; `default` when left out |
| `vm`, `namespace`, `context` | the virtual machine for `d8`, and the kubeconfig context when it is not the current one |
| `container` | the Docker container; for `k8s`, the container in the pod when it has several |
| `pod`, `namespace`, `context` | the pod for `k8s`, and the kubectl context when it is not the current one |
| `via` | another target to go through: the jump, or the `d8` command, runs there instead of on this computer |
| `sudo`, `sudo_password` | on a target used in `via`: run the `d8` command there as root; the command on your computer that prints the password |
| `images` | `false` to keep box's `xclip` and `wl-paste` off the machine |
| `sync` | files under your home that box keeps the same on the machine: a path, or `from` and `to` for a different path there |
| `secrets` | files that exist on the machine only while a session is open: the `path` there and the `command` here that prints it |
| `ssh` | extra arguments for ssh |
| `agent` | `true` forwards the SSH agent, `false` forbids it; unset leaves it to ssh |
| `start`, `stop` | shell commands that bring the machine up and down; `start` runs before every connection, so it must be safe to repeat |
| `session`, `dir` | the tmux session (`work`) and the directory a new one starts in |
| `tmux` | `false` for a plain login shell |

A misspelt key is an error, not a setting that silently does nothing.

### Containers

box works with SSH machines, and a container can be one. It needs an SSH server
in its image and your public key in `authorized_keys`; it does not need a
published port or even a running server. `docker exec` or `kubectl exec` carries
the connection, and the server is started for it alone:

```yaml
targets:
  api:                     # a container on this computer
    type: docker           # or podman
    container: api
    user: dev
    agent: true

  api-on-build:            # the same on another machine: docker runs there
    type: docker
    container: api
    via: build

  web:                     # a pod
    type: k8s
    pod: web-0
    namespace: team
    container: app         # when the pod has several
    context: staging       # when it is not the current one
    via: master-0          # kubectl runs there; with "sudo: true" there, as root

  published:               # a container that publishes its SSH port is a host
    host: localhost
    port: 2222
```

Because it is plain SSH, nothing is missing: the agent, tmux, `sync`, `secrets`,
one kept connection. A container without an SSH server is not supported, and
ssh says so when it cannot find one. `box` starts a stopped Docker container
before entering it and does not create one. A container's host key is not
checked: it changes whenever the container is made again, and the way to it,
the Docker socket or the cluster's API, already says whose it is.

### What is made here and needed there

Some things are produced on your computer and used on the machine: an SSH
certificate that a company tool signs every hour, the list of hosts it writes.
Installing and registering that tool on every machine is the wrong answer.
`sync` sends the files instead:

```yaml
targets:
  vm:
    type: lima
    agent: true
    sync:
      - ~/.ssh/id_ed25519-cert.pub
      - from: ~/.ssh/work_hosts
        to: ~/.ssh/config.d/work
```

They are copied to the same path under the home on the machine, or to the one
you name, when a session opens, and again whenever they change while it is open. The private key never
travels: ssh on the machine uses the certificate with the key in your forwarded
agent. Do not list secrets here; a synced file is a file on the machine.

### Secrets for the length of a session

A token that a program insists on reading from a file should not stay on the
machine after you leave. `secrets` names the file there and the command here
that prints it, your password manager:

```yaml
targets:
  vm:
    secrets:
      - path: ~/.netrc
        command: pass show work/netrc
      - path: ~/.config/gh/token
        command: gopass show -o gh/token
```

When a session opens, box runs the commands on your computer (the store asks
for its passphrase as usual) and puts the results in the machine's memory, never
on its disk, behind a link at the path. They are removed when the session ends,
and within half a minute of a connection that died. A file that is already at
the path is never replaced.

While the session is open, anything running as you on the machine can read
them. That is what a session is; the point is that nothing is left after it.

### Nothing but ssh on this computer

A VM in a cluster needs the `d8` binary and a kubeconfig to be reached (`d8`
talks to the cluster itself; `kubectl` is not needed). They do not have to live
on your laptop. With `via`, the command runs on a machine that already has them:

```yaml
targets:
  vm:
    type: lima

  cluster:
    type: d8
    vm: dev
    namespace: team
    user: cloud
    via: vm              # d8 and the kubeconfig stay in the VM
```

`box cluster` brings the VM up, and ssh reaches the cluster VM through it. The
same key makes any target a jump host for another. Nothing of yours is left on
the machine in the middle: `sync`, `secrets` and the agent go to the target only.

Where the cluster credentials belong to root, say so on the machine in the
middle:

```yaml
targets:
  master-0:
    host: master-0.example.com
    sudo: true                            # d8 runs under sudo here
    sudo_password: pass show work/sudo    # optional; otherwise box asks

  dev:
    type: d8
    vm: dev
    namespace: team
    via: master-0
```

The password is asked for once, only if sudo there wants one, and not at all
while a connection to `dev` is already open. It travels inside the SSH
connection to sudo's standard input and appears in no command line.

## The clipboard

A program on a remote machine has one way to reach your clipboard: it prints an
escape sequence (OSC 52) and hopes the terminal understands. Some terminals do.
Terminal.app does not, and the text is lost without a word.

`box` stands between ssh and your terminal and reads the stream itself. A copy
request is taken out and handed to `pbcopy`, `wl-copy` or `xclip`; everything
else passes through byte for byte. Two rules keep it safe:

- The machine may **write** your clipboard. A request to **read** it is dropped:
  the answer would be your clipboard typed into the remote machine.
- Where this computer has no clipboard, requests are left in the stream for the
  terminal.

Nothing is installed on the machine for this.

## Screenshots

Take a screenshot on your computer and press Ctrl+V in a coding agent on the
machine: the image is there. A program on a remote machine looks for an image
with `xclip` or `wl-paste`, finds no clipboard and gives up. box puts scripts
under those two names into `~/.local/bin` on the machine, and while a session
is open they ask your computer instead.

- **Only images, only when asked.** The text on your clipboard is never given
  to the machine, whatever it asks for: it may be a password.
- **Nothing is replaced.** A tool of your own with one of those names stays.
  Without a session the scripts hand over to the real program, if there is one.
- `images: false` in a target keeps box from putting anything there.

The machine needs `bash`, and `~/.local/bin` on the PATH, where Debian and
Ubuntu put it once the directory exists.

## What is next

`box` is young. This is what exists and what is designed
([docs/design.md](docs/design.md) argues every item):

| | |
|---|---|
| ✅ | sessions in tmux, named and default targets, hosts without configuration |
| ✅ | the clipboard from the machine, in any terminal |
| ✅ | one kept connection per machine |
| ✅ | machine types: `ssh`, `lima`, `d8`, `docker`, `podman`, `k8s`; a target reached through another (`via`) |
| ✅ | files kept in step on the machine (`sync`): certificates, host lists |
| ✅ | secrets from your password manager, on the machine for the session only |
| ✅ | screenshots: paste an image from your clipboard into an agent on the machine |
| ⏳ | links: `xdg-open` on the machine opens your browser, `localhost` logins included |
| ⏳ | ports: a web UI started on the machine answers on your `localhost` |
| ⏳ | credentials on demand: API keys, Git, the GPG agent, never written anywhere |
| ⏳ | a session that survives a new network or a sleeping laptop without a new login |

## Commands

```
box                   the session on the default target
box TARGET            the session on that target, or on any host ssh knows
box TARGET SESSION    another tmux session there
box ls                the configured targets
box up TARGET         bring the machine up
box down TARGET       stop it
box version
```

`box completion bash` (or `zsh`, `fish`) prints a completion script: commands and
your targets on Tab.

## Building and testing

```sh
go build ./cmd/box
go test -race ./...
golangci-lint run ./...
```

CI runs the same on Linux and macOS, builds for OpenBSD, and installs a release
built on the spot with `install.sh`.

## License

Apache 2.0.
