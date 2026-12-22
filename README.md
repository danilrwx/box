<div align="center">

<img src="docs/img/logo.svg" width="96" alt="box">

# One command to the machine you work on.

A VM on this computer, a server under the desk, a pod, a container: `box` takes
you to your session there and makes the machine feel local. What you copy lands
on your own clipboard, a screenshot pastes into the agent. In any terminal.

[![ci](https://github.com/danilrwx/box/actions/workflows/ci.yml/badge.svg)](https://github.com/danilrwx/box/actions/workflows/ci.yml)
[![go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![license](https://img.shields.io/badge/license-Apache%202.0-blue)](LICENSE)
[![release](https://img.shields.io/github/v/release/danilrwx/box?label=release)](https://github.com/danilrwx/box/releases/latest)

[Why](#why) · [Quick start](#quick-start) · [Targets](#targets) · [What comes with you](#what-comes-with-you) · [What is next](#what-is-next) · [Guide](docs/guide.md)

</div>

```console
$ box server
```

That is the whole interface: one binary on your computer and the ssh you
already have. No configuration is needed for a host that ssh knows, and nothing
is installed on the machine.

<p align="center">
  <img src="docs/img/overview.svg" width="860" alt="One computer in front, any machine behind, one connection between them">
</p>

## Why

Heavy work moved off the laptop: builds, clusters, coding agents that run for
hours. The machine got better and the desk got worse. You copy a line in Vim and
it is not in your clipboard. You take a screenshot and the agent cannot see it.
The connection drops and the key is asked for again.

`box` is the thin layer that makes the machine feel local again. It does not
create machines, set them up, start or stop them: it is the bridge over ssh.
It gets you in and keeps the small things working.

- **One command, one session.** `box` attaches to your session on the machine,
  creating it the first time, in tmux, zellij or what you name. Close the
  laptop; the work stays.
- **The clipboard comes home.** Yank in Vim, copy in tmux, `/copy` in Claude
  Code: the text is on your computer's clipboard, even in a terminal that never
  supported it.
- **Screenshots go there.** Ctrl+V in an agent on the machine pastes the image
  from your clipboard.
- **Notifications come home.** `notify-send` on the machine shows on your
  screen, under the machine's name.
- **The key is asked for once.** One connection per target is kept and shared.
- **It is still your ssh.** `box` runs the system `ssh`: your `~/.ssh/config`,
  jump hosts, agent and hardware keys work as they always did.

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

The client runs on macOS, Linux and OpenBSD. The machine needs an SSH server.
With tmux there the session outlives the connection; without it you get a
shell.

## Targets

Machines you return to get a name in `~/.config/box/config.yaml`:

```yaml
default: vm

targets:
  vm:                    # a Lima VM on this computer, started if it is not running
    type: lima
    dir: ~/w

  server:                # a host; its name is all ssh needs

  web:                   # a pod
    type: k8s
    pod: web-0
    namespace: team

  api:                   # a container
    type: docker
    container: api
```

```console
$ box                    # the default target
$ box ls
  TARGET  TYPE    MACHINE
  api     docker  container api
  server  ssh     host server
* vm      lima    Lima instance default
  web     k8s     pod web-0 in namespace team
```

| Type | The machine | Reached with |
|---|---|---|
| `ssh` | any host; the default | your ssh configuration |
| `lima` | a Lima VM on this computer | Lima's own ssh configuration |
| `k8s` | a pod | `kubectl exec` |
| `docker`, `podman` | a container | `docker exec`, `podman exec` |
| `d8` | a VM in Deckhouse Virtualization | `d8 v port-forward` |

box works with SSH machines. A pod or a container is one when its image has an
SSH server and your key; no port has to be published. A target can also be
reached through another one (`via`), so that `kubectl` and its credentials stay
on a machine that already has them. The [guide](docs/guide.md) has every key.

## What comes with you

| | |
|---|---|
| **The clipboard** | What a program on the machine copies is put on your clipboard by box itself, so the terminal does not have to understand. `something \| xclip` on the machine works too. Enable it with `clipboard_write: true` for a trusted target. |
| **Screenshots** | A program that asks `xclip` or `wl-paste` for an image gets the one on your clipboard. Enable image access with `images: true` for a trusted target. |
| **Dropping a file** | With `drop: true`, a file dragged onto the terminal is put on the machine, and the path the terminal inserted becomes the path there: an agent opens the file itself. |
| **Notifications** | `notify-send` on the machine shows on your screen, under the target's name. Enable it with `notifications: true`. |
| **Opening** | With `open: true`, `xdg-open` on the machine opens a web address in your browser. `receive_files: true` lets the machine send media files. `open_files: true` also opens them in your local viewer. |
| **A shared folder** | `share: ~/exchange` keeps a folder the same on both sides while a session is open: put a file in on one, it is on the other. |
| **Ports** | `ports: [3000]` brings a port of the machine to your `localhost`. A `localhost` page opened from the machine, or a sign-in that comes back to one, can forward its port with `open_ports: true`. |
| **Files** (`sync`) | Files made on your computer and needed there, an SSH certificate or a list of hosts, are kept the same on the machine while you work. |
| **Secrets** (`secrets`) | A token from your password manager is on the machine, in memory, for as long as the session lasts, and gone within half a minute of a connection that died. After your laptop sleeps it is put back. |
| **Variables** (`env`) | An API key is in your shells on the machine while the session is open and gone from them when it ends, or given to one program alone with `box-env`. |
| **The SSH agent** (`agent`) | Git and ssh on the machine use the key that stays on your computer. |

Each is explained in the [guide](docs/guide.md).

## What is next

`box` is young. This is what exists and what is designed
([docs/design.md](docs/design.md) argues every item):

| | |
|---|---|
| ✅ | sessions held by tmux, zellij, herdr or a command of your own; hosts without configuration |
| ✅ | hosts, Lima VMs, pods, containers, Deckhouse VMs; one target through another |
| ✅ | the clipboard from the machine, in any terminal |
| ✅ | screenshots: an image from your clipboard into an agent on the machine |
| ✅ | a file dragged onto the terminal lands on the machine; the pasted path is its path there |
| ✅ | files kept in step and a folder shared both ways; secrets and environment variables for the length of a session |
| ✅ | notifications from the machine on your screen; `xdg-open` there opens links in your browser, photos and videos in your viewer |
| ✅ | ports: a web UI started on the machine answers on your `localhost`; a sign-in page that sends the browser back to a port of the machine works |
| ⏳ | credentials on demand: API keys, Git, the GPG agent, never written anywhere |
| ⏳ | a session that survives a new network or a sleeping laptop without a new login |

## Commands

```
box                   the session on the default target
box TARGET            the session on that target, or on any host ssh knows
box TARGET SESSION    another session there
box ls                the configured targets
box default [TARGET]  the target of a bare "box": show it, or choose it
box version
```

`box completion bash` (or `zsh`, `fish`) prints a completion script: commands and
your targets on Tab. Leave a session the way its multiplexer detaches, `Ctrl-b
d` in tmux; it stays on the machine.

## Building and testing

```sh
go build ./cmd/box
go test -race ./...
golangci-lint run ./...
```

## License

Apache 2.0.
