<div align="center">

<img src="docs/img/logo.svg" width="96" alt="box">

# One command to the machine you work on.

A VM on this computer, a server under the desk, a VM in a cluster: `box` takes you
to your tmux session there, and what you copy on the machine lands on your own
clipboard. In any terminal.

[![ci](https://github.com/danilrwx/box/actions/workflows/ci.yml/badge.svg)](https://github.com/danilrwx/box/actions/workflows/ci.yml)
[![go](https://img.shields.io/badge/go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![license](https://img.shields.io/badge/license-Apache%202.0-blue)](LICENSE)
[![release](https://img.shields.io/github/v/release/danilrwx/box?label=release)](https://github.com/danilrwx/box/releases/latest)

[Why](#why) · [Quick start](#quick-start) · [Targets](#targets) · [The clipboard](#the-clipboard) · [What is next](#what-is-next) · [Commands](#commands)

</div>

```console
$ box xeon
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
  Deckhouse Virtualization. Another kind is three lines of configuration.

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
$ box xeon          # a host from ~/.ssh/config: nothing to configure
$ box xeon api      # a second session on the same machine
```

The machine needs `tmux`. The client runs on macOS, Linux and OpenBSD.

## Targets

Machines you return to get a name in `~/.config/box/config.toml`:

```toml
default = "vm"

[target.vm]              # a Lima VM on this computer, started if it is not running
preset = "lima"
dir = "~/w"

[target.xeon]            # a host; its name is all ssh needs

[target.build]
host = "build.example.com"
user = "dev"
agent = true             # forward the SSH agent
ssh = ["-J", "jump"]     # anything else ssh should hear

[target.cluster]         # a VM in Deckhouse Virtualization
preset = "d8"
vm = "dev"
namespace = "danil"
user = "cloud"
```

```console
$ box                    # the default target
$ box ls
  TARGET   PRESET  SSH
  build    ssh     dev@build.example.com
  cluster  d8      cloud@dev.danil
* vm       lima    lima-default
  xeon     ssh     xeon
```

| Key | What it does |
|---|---|
| `preset` | `ssh` (the default), `lima` or `d8` |
| `host`, `user` | where ssh goes; `host` defaults to the target's name |
| `instance` | the Lima instance, `default` when left out |
| `vm`, `namespace` | the virtual machine for `d8` |
| `ssh` | extra arguments for ssh |
| `agent` | `true` forwards the SSH agent, `false` forbids it; unset leaves it to ssh |
| `start`, `stop` | shell commands that bring the machine up and down; `start` runs before every connection, so it must be safe to repeat |
| `session`, `dir` | the tmux session (`work`) and the directory a new one starts in |
| `tmux` | `false` for a plain login shell |

A misspelt key is an error, not a setting that silently does nothing.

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

## What is next

`box` is young. This is what exists and what is designed
([docs/design.md](docs/design.md) argues every item):

| | |
|---|---|
| ✅ | sessions in tmux, named and default targets, hosts without configuration |
| ✅ | the clipboard from the machine, in any terminal |
| ✅ | one kept connection per machine |
| ✅ | presets: `ssh`, `lima`, `d8` |
| ⏳ | screenshots: paste an image from your clipboard into an agent on the machine |
| ⏳ | links: `xdg-open` on the machine opens your browser, `localhost` logins included |
| ⏳ | ports: a web UI started on the machine answers on your `localhost` |
| ⏳ | credentials on demand: API keys, Git, the GPG agent, with nothing stored on the machine |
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
