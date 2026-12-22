# Design

Status: the first step of [Order of work](#order-of-work) exists: the client, the
`ssh`, `lima` and `d8` types, the pseudo-terminal and the clipboard through
OSC 52. Everything else here is design. What was checked, and how, is in
[Verified](#verified); what was not is in [Open questions](#open-questions).

## The product

Comfortable access to a machine you write code on, by hand or with agents: a local
VM, a server, a VM on a server or in a cluster. One command leads to your session;
the clipboard, screenshots, links, ports, files and credentials work as if the
machine were local.

`box` manages access, not machines. Out of scope:

- **Setting a machine up.** Your own script does that (a dotfiles installer, for
  example); `box setup` only copies and runs it.
- **Creating machines.** That stays with `limactl`, `kubectl`, a cloud console.
- Orchestration, teams, a web interface.

Switching a machine on and off is at the edge: `box` does not know hypervisors, it
runs the two commands a target names (see Backends).

## What it looks like

```sh
box                  # the session on the default target
box server             # another target
box server api         # a named session there
box ls               # targets and their state
box setup TARGET     # copy and run your setup script (planned)
box cp, box mount, box forward   # planned
```

Targets live in one YAML file:

```yaml
default: vm

targets:
  vm:                  # a VM on this computer
    type: lima

  server:                # just a host from ~/.ssh/config

  cluster:             # a VM in Deckhouse Virtualization
    type: d8
    vm: dev
    namespace: team
    user: cloud
    via: vm            # reached from the VM, which has d8
```

## Parts

```
client (macOS / Debian / OpenBSD)            machine
┌──────────────────────────────┐            ┌──────────────────────────┐
│ box (the command)            │            │ box (the same binary)    │
│   └ pseudo-terminal          │            │   ├ sessions in tmux     │
│ box daemon (background)      │◄──────────►│   ├ shims: xclip,        │
│   ├ connections to targets   │  transport │   │   wl-copy, xdg-open  │
│   ├ clipboard, notifications │            │   └ files, ports         │
│   └ screenshot watcher       │            └──────────────────────────┘
│ backends: ssh, lima, d8, …   │
└──────────────────────────────┘
```

- A **backend** says how to reach a machine over SSH, and nothing else. Creating,
  starting, stopping and removing a machine was once meant to be its work too; it
  is the work of the tool that owns the machine, and box never does it.
  Everything below is written once, on top of SSH.
- The **daemon** on the client keeps the connections, so the clipboard and files
  work whether or not a terminal window is open. `box` works without it, only
  without the background features.
- The **binary on the machine** is the same one. The client uploads it on first
  connect and replaces it when versions differ.

## Backends

A target needs one thing: what to put in front of `ssh` to reach it. That is an
ordinary SSH option, so nothing above knows what kind of machine it is. Starting
and stopping are optional commands in the target, run as they are:

```yaml
targets:
  vm:
    host: lima-default
    ssh: ["-F", "~/.lima/default/ssh.config"]
```

A type fills these in from a shorter description:

| Type | The machine | How SSH reaches it |
|---|---|---|
| `ssh` | any host | `~/.ssh/config`, jump hosts included |
| `lima` | a VM on this computer, or `on` another host | Lima's own `ssh.config` |
| `d8` | a VM in Deckhouse Virtualization | `ProxyCommand d8 v port-forward --stdio=true VM.NAMESPACE 22` |
| `docker` | a container with an SSH server in its image | `ProxyCommand docker exec -i NAME sshd -i` |
| `k8s` | a pod with an SSH server in its image | `ProxyCommand kubectl exec -i POD -- sshd -i` |

`d8` goes through the Kubernetes API. `d8 v port-forward` can carry UDP as well as
TCP, but both ride the same API connection, so UDP there buys nothing: such a VM
gets the session over a forwarded TCP port. Its speed is that of the API
connection, but a reconnect is only a new port-forward.

### What this computer has to have

The aim is a client with nothing on it but `box` and `ssh`. A type that needs a
tool breaks that: `d8` needs its binary and a kubeconfig (not `kubectl`: it
speaks to the API itself), `lima` needs Lima.

`via: TARGET` moves the reaching to another target. The line that gets to the
machine (`ssh -W` for a host, the `d8` command for a cluster VM) is run on that
target over ssh, as this target's ProxyCommand. The tool and its credentials
stay on a machine that has them anyway. One hop only: a chain of them is `~/.ssh/config`'s job.

Often the credentials on that machine are root's (a cluster master: the
kubeconfig is in root's home). `sudo: true` on the machine in the middle runs
the command there under sudo. The difficulty is that the only channel to it is
the pipe that is about to carry the SSH connection. So the ProxyCommand is box
itself (`box _proxy`): it sends the password as the first line and then steps
aside. On the far side a few lines of shell read that line, hand it to
`sudo -v` only if sudo asks, and start the command with the pipe untouched.
A refused password ends everything at once instead of leaving ssh waiting.
The password is not asked for when the connection is already open or sudo
wants none; it lives in box's memory and in the environment of its ssh for
the time of the login.

This relies on sudo remembering the password between `sudo -v` and the command
in the same shell, which is its default without a terminal. Tried for real: a
pod entered through a cluster master where sudo asks for a password and the
kubeconfig is root's; the master's process list showed root's kubectl carrying
the connection. (A first try seemed to pass and had not gone through the master
at all: the target shared a kept connection with another target for the same
pod. Hence a connection per target.)

Lima cannot go through `via`: it is what runs the local VM, so it is on this
computer by definition. A VM under Lima on another host is that host as the
`via` and the VM's address as an `ssh` target.

Talking to the Kubernetes API from `box` itself would remove `d8` too, at the
price of the cluster's whole authentication zoo inside our binary. Not planned.

box has one interface: a machine with an SSH server. A container or a pod is
supported when it has one, and how the connection gets there is the type's
business. It does not need a port. `sshd -i` serves a single connection on its
standard input, so `docker exec -i NAME sshd -i` and `kubectl exec -i POD --
sshd -i` are ProxyCommands like any other, and with `via` and `sudo` they nest
exactly as the `d8` command does. A container that publishes its SSH port is
simply a host with a `port`.

The `d8` type was tried against a real cluster: a VM made for the purpose,
entered with `d8 v port-forward` from a laptop-side kubeconfig, with tmux, the
clipboard, `sync`, a secret (in `/run/user`, as meant) and the agent.

Tried against a real container (Podman, Debian with `openssh-server`): the
session in tmux, a copy from tmux reaching the client's clipboard, `sync`, a
secret that is there during the session and gone after it, the forwarded agent,
all over one connection. The same against a real pod through `kubectl exec`,
which found that `sshd -i` must be told to log to its standard error there.
Not yet tried: Docker itself.

Entering a container with `docker exec` alone was written and removed. It gave
a shell and the clipboard, and nothing that rides on SSH: no agent, no kept
connection, no forwarding, and every later feature (images, links, ports) would
have needed a second implementation for it. A machine that does not meet the
interface is not supported; that is cheaper than a second-class kind of target.

Another hypervisor is one more type, or no type at all: three lines in the
config.

## Transport

Two layers. The **session** is ours: after the first login the two sides share a
one-time key, and every feature is a stream inside one resumable session. The
**carrier** only moves bytes and may be replaced under a living session:

| Carrier | When | A reconnect needs |
|---|---|---|
| QUIC over UDP | the machine is reachable directly | nothing: the session moves to the new address |
| TCP to the machine's `box` port | UDP does not pass | a new TCP connection |
| TCP through a port-forward (`d8 v port-forward`, `kubectl`) | the machine is in a cluster | a new port-forward: cluster credentials, not the SSH key |
| a stream inside the kept SSH connection | behind a jump host, or nothing else works | a new SSH login when that connection dies |

1. The first connection is always the system `ssh`: your config, jump hosts, the
   agent and its confirmation dialog all work as they do today. It uploads the
   binary, starts it and exchanges the session key.
2. The client then picks the best carrier that works and keeps the session on it.
3. A dropped link, a new network, a sleeping laptop: the session resumes on a new
   carrier with the session key. Except on the last carrier, the SSH key is not
   touched again and no confirmation dialog appears. This is Mosh's model, without
   being tied to UDP.
4. A jump host's SSH connection is opened once and shared by every target behind
   it.

Local echo (showing typed characters before the server confirms them) is not in
the first version. It needs the client to model the screen; on a local network it
is not needed.

## Features

| Feature | How |
|---|---|
| Clipboard from the machine | OSC 52 caught in the terminal stream; shims for `xclip`, `wl-copy`, `xsel`, `pbcopy` |
| Images to the machine | scripts named `xclip` and `wl-paste` on the machine ask the client for the image |
| Files dropped on the terminal | the terminal inserts the local path as a bracketed paste; a filter on the keyboard puts the file on the machine (the shared folder, else `~/.box/incoming`) and rewrites the paste to the path there |
| Links | a script named `xdg-open` on the machine hands an `http(s)` address to the client, for a target with `open: true`. A `localhost:PORT` address, or one carried along as the place to come back to, gets its port forwarded first with `open_ports: true`. Still to come: `$BROWSER` and `sensible-browser` |
| Pictures and films from the machine | the same `xdg-open` sends the file to the client, which opens it with its own viewer and keeps it for a day. Only kinds that show: nothing that runs |
| Ports | from the config (`ports`), over the shared connection, for the length of the session; and for links when `open_ports: true` is set. Still to come: noticing new listening ports on the machine and offering them |
| Files | `box cp` both ways |
| A client directory on the machine | reverse sshfs: the client serves SFTP into a session stream, `sshfs` on the machine mounts it. No FUSE on the client. The screenshots directory is the first use |
| The machine's files on the client | `box mount` with `sshfs`, where the client has FUSE |
| Notifications | a script named `notify-send` on the machine hands the notification to the client over a connection of its own; without a session it is kept and told as one when the next opens. Not a sequence in the terminal stream: a service has no terminal, and not every terminal or multiplexer lets one through |
| Sessions | tmux on the machine; they survive any disconnect |

## Sessions and leaving them

A session outlives the connection only if something on the machine holds its
terminal. Today that is tmux, and leaving is tmux's own detach (`Ctrl-b d`).
With `tmux = false` nothing holds it: the shell is a child of the connection, and
closing one ends the other, with whatever ran inside.

The binary on the machine can be the holder itself: it keeps the terminal and the
program, and a connection only looks at them. Then:

- A lost connection and a deliberate detach are the same event. The session
  stays; the next `box TARGET` shows it again.
- Leaving is `Enter ~ .`, the sequence ssh already taught everyone. Over SSH it
  is ssh that hears it; on our own carriers box hears it itself. No new key.
- Coming back needs the screen redrawn. A holder that does not model the screen
  can only make the program redraw (a window-size signal) and replay the last
  output it kept; a shell's older lines are gone. tmux models the screen, and
  that is the price of being without it.

Which multiplexer is the user's choice (`multiplexer`, or `attach` for a command
of their own), and box needs none: tmux is used where the machine has it, a
shell where it does not. Windows, panes, scrollback and a correct redraw come
with a multiplexer. The holder is for machines without tmux and for people who run tmux on
their own computer and do not want a second one inside it.

## Images from the client's clipboard

A program on the machine that wants an image from the clipboard runs `xclip` or
`wl-paste` (how Claude Code does it is under Verified). box puts one shell
script under both names into `~/.local/bin` on the machine. While a session is
open, a second ssh runs the machine's end of a channel: a named pipe in the
runtime directory and a loop that carries a question to box and the answer
back. The script writes its question with its own process number and waits for
a file of that number; without a live session it hands over to the real tool.
All of it is shell, so nothing has to be installed.

The answers were first read from a second pipe under a lock. That mixed them up
when several programs asked at once on a fast machine, and a program killed
while it held the lock shut out everyone after it. A file per asker shares
nothing, so there is nothing to mix up and nothing to hold.

Why `~/.local/bin` and not a directory of our own put on the session's PATH:
tmux starts a login shell in every pane, and a login shell's profile sets the
PATH anew. That directory is the one the profile itself adds ahead of the
system's.

The channel answers two questions, "which types" and "the PNG", and nothing
else. Text never leaves the client: a clipboard holds passwords, and a machine
that could read it would only need to ask. This is the one place where the
machine reads from the client at all.

Tried against a real container over real ssh, with a stand-in for the client's
clipboard that held an image and a password: the image arrived whole through
both tools, and the request for text never reached the client's clipboard. Not
yet tried: the real Claude Code pressing Ctrl+V, and the macOS reader
(`osascript`, the clipboard as PNG).

## Credentials

Nothing secret is stored on the machine. It is asked for on the client, when
needed, for as long as the session lives.

| What | How it reaches the machine |
|---|---|
| SSH agent | the client's agent socket appears on the machine, through the session and not only through `ssh -A`, so it survives a change of carrier. The agent's own confirmation stays |
| GPG agent | the client's restricted socket (`S.gpg-agent.extra`) becomes the machine's agent socket; the machine holds public keys only |
| API keys and tokens | named in the config, read on the client from its keychain, `pass` or environment. Given to a program as environment variables through `box-env` (built: a session's environment cannot be taken back, a file in memory can), or on demand through a helper (`box secret NAME`) for tools that can call one: Claude Code's `apiKeyHelper`, a Git credential helper |
| Git over HTTPS | `git credential` on the machine asks the client |
| Browser logins | a link opens on the client, its `localhost` port forwarded first (see Features) |

Public things made on the client travel as files: `sync` in a target keeps them
the same on the machine. The case it was made for is a company access tool that
signs the SSH key into a certificate every hour and writes the list of hosts: it
is installed and registered once, on the client, and the machine gets the
certificate and the list. ssh there pairs the certificate with the private key
in the forwarded agent. For now the files are sent over ssh while a session is
open; the daemon will keep them in step without one.

Secrets that a program will only read from a file get the middle way, `secrets`:
the content comes from a command on the client (a password manager), lives in
the machine's memory (the runtime directory, a tmpfs) behind a link at the path,
and a keeper process there removes both when its input ends or stays silent for
thirty seconds. Ending and dying look the same to it, which is the point: the
client does not have to be alive to clean up. What it cannot do: keep the secret
from other processes of the same user while the session lasts, survive the
keeper being killed (the next session should sweep such leftovers; not done
yet), or keep memory out of swap where the machine has swap.

Encrypting the file on the machine instead was considered and dropped: a
program needs the plain bytes somewhere, so the plain copy is what has to be
guarded, and the key would come from the client anyway.

So there are three kinds, by how long the machine has them: `sync` always,
`secrets` for a session, on demand for one use.

Two things to keep in mind. A variable given to tmux lives in the tmux server
after we disconnect, so a helper that asks each time is better wherever the tool
supports one. And whoever is root on the machine can use everything forwarded
while we are connected: that is why confirmation on the client matters.

Tokens for private module and package hosts belong here too. A `.netrc` is a
file with the token in it, which is exactly what should not sit on the machine.
Go can ask a command for credentials instead (`GOAUTH`), and Git a credential
helper; `box` on the machine can be both, asking the client each time. Until
then the way without a token is SSH: `insteadOf` from the host's HTTPS address
to `ssh://git@HOST/`, with the forwarded agent doing the rest.

Still to look at: cloud and Kubernetes credentials (exec plugins that could ask
the client the same way), a port on the client offered to the machine (a local
proxy or model), a proxy through the machine into its network.

## Trust

The machine is trusted less than the client.

- Clipboard access, notifications, browser opening, media transfers, dropping a
  file on the terminal and agent forwarding each require permission in the
  target configuration. A remote process can ask for the current PNG whenever
  `images: true` is active.
- `open: true` permits HTTP(S) links. `open_ports: true` also permits automatic
  loopback forwards. `receive_files: true` saves media privately for the user to
  inspect and open. With `open_files: true`, the client also opens saved media
  in the local viewer. This requires `receive_files: true`.
- `agent: true` lets the remote account use the local agent. Confirmation and
  destination restrictions depend on how the identities were loaded. Container
  and pod SSH host keys are checked like other SSH host keys.

## Weak points

- **A binary on the machine is required** for most features. Where nothing may be
  installed, what remains is the terminal and OSC 52.
- **The best carrier needs UDP.** Over TCP a lost packet stalls every stream for a
  moment, and behind a jump host a long outage means a new SSH login.
- **Mounting the machine's files on macOS** needs third-party software (see
  Verified). Sharing a client directory with the machine does not.
- **No local echo** in the first version: over a slow link typing lags.
- **Shims are fragile.** A program that reaches the clipboard in its own way goes
  past them.
- **Three client systems and several backends** are a lot to test for one person.

## What to watch while building

- The **pseudo-terminal must be invisible**: window size, mouse, colours, paste,
  signals. A mistake here spoils all work, not one feature. Test with Vim, tmux
  and Claude Code from the first day.
- **OSC 52 arrives in pieces** and may be wrapped by tmux (DCS passthrough) or
  screen (chunked DCS). Parse it as a stream, with a size limit.
- **Client and machine versions drift.** Version the protocol from the start.
- **Two architectures** for the machine binary (amd64, arm64): embedded in the
  client or downloaded by checksum.
- **OpenBSD**: no Lima, its own pseudo-terminal and clipboard details. Test
  separately.
- **Several clients on one machine**: the clipboard goes to the one the last input
  came from.

## Code

```
cmd/box              main: nothing but the exit code
internal/cli         the command surface (urfave/cli); its edges to the world
                     are fields, so tests replace ssh and the shell
internal/config      the YAML file, the types, a target resolved into a Machine
internal/ssh         command lines for the system ssh; shell quoting
internal/term        a command behind a pseudo-terminal of our own
internal/osc         the stream filter that takes clipboard requests out
internal/drop        the keyboard filter that puts a dropped file on the machine
internal/clipboard   this computer's clipboard: text in, an image out
internal/paste       the image channel: the machine's scripts and box's answers
internal/version     what the release build stamps in
```

Each package knows one thing and depends downwards only: `cli` wires the rest,
`config` and `osc` depend on nothing of ours. What the machine side will need
(the shims, the session protocol) gets its own packages next to these.

## Order of work

1. Client, `ssh` backend, pseudo-terminal, clipboard through OSC 52. Useful alone.
2. The binary on the machine: shims, links, images, files.
3. Credentials: agents, secrets on demand. 
4. The session protocol and its carriers: TCP first, then QUIC.
5. Noticing ports, mounting, the project page.

## Verified

### How Claude Code copies and pastes

Read from the code of Claude Code 2.1.333 for Linux (strings of the binary), not
observed running.

Copying text does three things in turn:

1. Outside SSH (`SSH_CONNECTION` unset) it runs a native tool: `wl-copy`, `xclip`
   or `xsel` on Linux, `pbcopy` on macOS. **Under SSH it skips this step.**
2. In tmux (`$TMUX`) it runs `tmux load-buffer -w -`.
3. It writes OSC 52 to the terminal: raw, raw plus a DCS-wrapped copy in tmux,
   chunked DCS in screen.

So on a machine reached over SSH, Claude Code's copy arrives as OSC 52 (and as a
tmux buffer). Catching OSC 52 on the client covers it; the copy shims are for
other programs.

Pasting an image on Linux asks the clipboard tools directly:

- `xclip -selection clipboard -o -t TARGETS`, then `-o -t <type>`;
- `wl-paste --list-types`, then `wl-paste --type <type>`;
- with `WAYLAND_DISPLAY` set, `wl-paste` is tried first;
- accepted types: png, jpeg, jpg, webp, gif, bmp.

So an `xclip` shim that answers `TARGETS` and returns the image makes Ctrl+V with
a screenshot work on the machine. This code path does not look at
`SSH_CONNECTION`.

### Bracketed paste passes through tmux

Tried with tmux 3.5a in a pseudo-terminal: a pane that asks for bracketed paste
makes the tmux client ask the outer terminal for it too (`\x1b[?2004h`), and the
markers `\x1b[200~` and `\x1b[201~` written to the outer terminal reach the pane
around the pasted text. A terminal emulator that wraps a dropped path in these
markers is what the drop filter counts on.

### Deckhouse Virtualization gives an SSH path

`d8 v port-forward --stdio=true %h %p` works as an SSH `ProxyCommand`; the `d8`
CLI builds the same string for `d8 v ssh` and for its Ansible inventory (seen in
the virtualization repository, `src/cli`). Not tried with `box`.

### QUIC in Go can move a connection

`quic-go` has client-side connection migration: `Conn.AddPath`, `Path.Probe` and
`Path.Switch`, in the package documentation since v0.51.0, with fixes through
v0.66.0. Not tried by us.

### Mounting

The direction that matters most needs nothing on the client. lima-vm/sshocker
(Go, Apache-2.0, Lima's predecessor) mounts a client directory on the remote host
with "reverse sshfs": `sshfs` is installed on the server, not on the client, and
the client only serves SFTP. Its README names an OpenSSH `sftp-server` driver as
the recommended one and a built-in Go one, and its packages include
`pkg/reversesshfs`. We read the README and the package list, not the code: how it
wires `sshfs` on the remote side is still to be read there.

The other direction, the machine's files on the client:


- **Linux**: `sshfs`.
- **OpenBSD**: `fuse(4)` is in the base system and `sysutils/sshfs-fuse` (2.10) is
  in ports.
- **macOS**: nothing built in. FUSE-T works without a kernel extension (NFS, SMB
  or FSKit backends) and macFUSE has an FSKit backend; both are third-party
  installs, and reports on sshfs over FSKit are mixed.

## Open questions

- Does the image shim work with a running Claude Code, and does anything else in
  it look at `SSH_CONNECTION` first?
- Does `quic-go`'s migration hold up when the client's address changes without
  warning (sleep, a new Wi-Fi), and how fast does it notice?
- Whether `box mount` (the machine's files on the client) is worth having on
  macOS at all, now that reverse sshfs covers sharing a client directory.
- Whether to import sshocker's `pkg/reversesshfs` or write the same over our own
  session stream, where there is no `ssh` process to hang it on.
- Whether mounting on OpenBSD needs root.
- The name: `box` is a working name.

## Sources

- quic-go package documentation: https://pkg.go.dev/github.com/quic-go/quic-go
- quic-go v0.66.0 release notes: https://github.com/quic-go/quic-go/releases/tag/v0.66.0
- FUSE-T: https://www.fuse-t.org/
- OpenBSD fuse(4): https://man.openbsd.org/fuse.4
- OpenBSD port sysutils/sshfs-fuse: https://openports.pl/path/sysutils/sshfs-fuse
- lima-vm/sshocker (reverse sshfs): https://github.com/lima-vm/sshocker
- wincent/clipper (a socket through SSH for the clipboard): https://github.com/wincent/clipper
- hqhq1025/clipaste (an xclip shim for images): https://github.com/hqhq1025/clipaste
