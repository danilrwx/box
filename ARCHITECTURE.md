# Architecture

Status: design. Nothing here is implemented. What was checked, and how, is in
[Verified](#verified); what was not is in [Open questions](#open-questions).

## The product

One binary that turns any machine into a workplace that behaves the same: a local
VM, a server, a VM on a server. One command leads to your session; the clipboard,
screenshots, links, ports and files work as if the machine were local.

Out of scope: setting up the environment (your own script does that, a dotfiles
installer for example), orchestration, teams, a web interface.

## What it looks like

```sh
box                  # the session on the default target
box xeon             # another target
box xeon api         # a named session there
box ls               # targets and their state
box up|down|rm TARGET
box setup TARGET     # copy and run your setup script
box cp, box mount, box forward
```

Targets live in one TOML file:

```toml
default = "vm"

[target.vm]            # a VM on this computer
backend = "lima"
template = "~/dotfiles/vm/lima.yaml"

[target.xeon]          # just a host
backend = "ssh"
host = "xeon"          # a name from ~/.ssh/config

[target.xeon-vm]       # a VM on that host
backend = "lima"
on = "xeon"

[target.xeon-vm.setup]
copy = "~/dotfiles"
run = "./install"

[target.cluster-vm]    # a VM in Deckhouse Virtualization
backend = "d8"
vm = "dev"
namespace = "danil"
user = "cloud"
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

- A **backend** creates, starts, stops and removes a machine, and says how to reach
  it over SSH. Nothing else. Everything below is written once, on top of SSH.
- The **daemon** on the client keeps the connections, so the clipboard and files
  work whether or not a terminal window is open. `box` works without it, only
  without the background features.
- The **binary on the machine** is the same one. The client uploads it on first
  connect and replaces it when versions differ.

## Backends

A backend answers two questions: how to switch the machine on and off, and what to
put in front of `ssh` to reach it. The second answer is an ordinary SSH option, so
nothing above the backend knows which one it is talking to.

| Backend | The machine | On and off | How SSH reaches it |
|---|---|---|---|
| `ssh` | any host | not ours to switch | `~/.ssh/config`, jump hosts included |
| `lima` | a VM on this computer, or `on` another host | `limactl` | Lima's own `ssh.config` |
| `d8` | a VM in Deckhouse Virtualization | `d8 v start`, `d8 v stop` | `ProxyCommand d8 v port-forward --stdio=true VM.NAMESPACE 22` |

`d8` goes through the Kubernetes API, so there is no UDP path to such a VM: it
always uses the SSH transport, and its speed is that of the API connection.
Creating the VM itself (a `VirtualMachine` manifest and its disk) stays with
`kubectl`; `box` starts, stops and enters what exists.

Another hypervisor is one more row: VirtualBox, libvirt, a cloud.

## Transport

1. The first connection is always the system `ssh`: your config, jump hosts, the
   agent and its confirmation dialog all work as they do today.
2. Over SSH the two sides exchange a one-time key and open their own channel over
   UDP (QUIC). Every feature is a stream inside it.
3. A dropped link, a new network, a sleeping laptop: the channel continues without
   a new login and without the key confirmation dialog. This is Mosh's model.
4. Where UDP does not pass, or the target is behind a jump host, everything runs
   over one kept SSH connection (ControlMaster) with ordinary reconnects. A jump
   host's connection is opened once and shared by every target behind it.

Local echo (showing typed characters before the server confirms them) is not in
the first version. It needs the client to model the screen; on a local network it
is not needed.

## Features

| Feature | How |
|---|---|
| Clipboard from the machine | OSC 52 caught in the terminal stream; shims for `xclip`, `wl-copy`, `xsel`, `pbcopy` |
| Images to the machine | the `xclip` / `wl-paste` shim asks the client for the image; a screenshots directory as the explicit fallback |
| Links | shims for `xdg-open`, `$BROWSER`, `sensible-browser`; a `localhost:PORT` link gets its port forwarded first |
| Ports | from the config; later, new listening ports are noticed |
| Files | `box cp` both ways, `box mount` |
| Notifications | a bell or notification sequence in the stream becomes a system notification |
| Sessions | tmux on the machine; they survive any disconnect |

## Trust

The machine is trusted less than the client.

- The machine may: put text on the client clipboard, open an `http(s)` link, show a
  notification.
- The client gives the machine one thing: an image from the clipboard, and only
  when the shim asks. Clipboard text never travels to the machine by itself.
- The SSH key stays on the client. The agent is forwarded with confirmation on
  every use; nothing here weakens that.

## Weak points

- **A binary on the machine is required** for most features. Where nothing may be
  installed, what remains is the terminal and OSC 52.
- **The best mode needs UDP.** Behind jump hosts and in closed networks the product
  is more modest.
- **Mounting on macOS** needs third-party software (see Verified).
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

## Order of work

1. Client, `ssh` backend, pseudo-terminal, clipboard through OSC 52. Useful alone.
2. The binary on the machine: shims, links, images, files.
3. The `lima` backend, local and on a remote host.
4. The UDP transport.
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

### Deckhouse Virtualization gives an SSH path

`d8 v port-forward --stdio=true %h %p` works as an SSH `ProxyCommand`; the `d8`
CLI builds the same string for `d8 v ssh` and for its Ansible inventory (seen in
the virtualization repository, `src/cli`). Not tried with `box`.

### QUIC in Go can move a connection

`quic-go` has client-side connection migration: `Conn.AddPath`, `Path.Probe` and
`Path.Switch`, in the package documentation since v0.51.0, with fixes through
v0.66.0. Not tried by us.

### Mounting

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
- Which mount to offer on macOS, or whether to offer one at all: `box cp` and a
  synced directory may be enough.
- Whether mounting on OpenBSD needs root.
- The name: `box` is a working name.

## Sources

- quic-go package documentation: https://pkg.go.dev/github.com/quic-go/quic-go
- quic-go v0.66.0 release notes: https://github.com/quic-go/quic-go/releases/tag/v0.66.0
- FUSE-T: https://www.fuse-t.org/
- OpenBSD fuse(4): https://man.openbsd.org/fuse.4
- OpenBSD port sysutils/sshfs-fuse: https://openports.pl/path/sysutils/sshfs-fuse
- wincent/clipper (a socket through SSH for the clipboard): https://github.com/wincent/clipper
- hqhq1025/clipaste (an xclip shim for images): https://github.com/hqhq1025/clipaste
