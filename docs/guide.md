# Guide

Everything `box` can be told, and what it does with it. The [README](../README.md)
is the short version; [design.md](design.md) argues why things are the way they
are.

- [The configuration](#the-configuration)
- [Kinds of machine](#kinds-of-machine): [hosts](#hosts), [Lima](#lima),
  [pods](#pods), [containers](#containers), [Deckhouse Virtualization](#deckhouse-virtualization)
- [Through another machine](#through-another-machine), and [as root there](#as-root-there)
- [Sessions](#sessions)
- [The clipboard](#the-clipboard)
- [Screenshots](#screenshots)
- [A file dropped on the terminal](#a-file-dropped-on-the-terminal)
- [Notifications](#notifications)
- [Opening things at home](#opening-things-at-home)
- [Ports](#ports)
- [Files kept in step](#files-kept-in-step)
- [A shared folder](#a-shared-folder)
- [Secrets for the length of a session](#secrets-for-the-length-of-a-session)
- [Environment variables](#environment-variables)
- [The SSH agent](#the-ssh-agent)
- [Every key](#every-key)

## The configuration

`~/.config/box/config.yaml`, or the file `BOX_CONFIG` names. Without one, `box
HOST` still works for any host ssh knows.

```yaml
default: vm            # what a bare "box" opens; not needed with one target

targets:
  vm:
    type: lima
  server:
```

A target's name is lower-case letters, digits, `-` and `_`. A key box does not
know is an error with its line, not a setting that silently does nothing.

With several machines, a bare `box` goes to the default one, and the default is
a command away:

```console
$ box ls
  TARGET  TYPE  MACHINE
* vm      lima  Lima instance default
  server  ssh   host server
$ box default server
$ box default
server
```

`box default TARGET` changes that one line of the file, or adds it at the top;
everything else in the file, comments included, stays as you wrote it.

## Kinds of machine

box has one interface: a machine with an SSH server. The `type` of a target says
how the connection gets to it.

### Hosts

```yaml
targets:
  server:                # the name is the host: ~/.ssh/config does the rest

  build:
    host: build.example.com
    user: dev
    port: 2222
    ssh: ["-J", "jump"]  # anything else ssh should hear
```

`type: ssh` is the default and need not be written. Jump hosts, keys and
certificates are your ssh configuration's business; box runs the system `ssh`.

### Lima

```yaml
targets:
  vm:
    type: lima
    instance: default    # the name in "limactl list"; "default" when left out
```

box uses the ssh configuration Lima writes for the instance. It does not start
the VM: that is Lima's, and a VM started from a terminal window can die with
the window. If the instance is not running, box says so and names the command
that brings it up, `limactl start default`.

### Pods

```yaml
targets:
  web:
    type: k8s
    pod: web-0
    namespace: team
    container: app       # when the pod has several
    context: staging     # when it is not kubectl's current one
    user: dev
```

The pod's image needs an SSH server (`openssh-server`) and your public key in
the user's `authorized_keys`. It does not need a Service, a published port or a
running sshd: `kubectl exec` carries the connection, and the server is started
for it alone. Because it is plain SSH from there on, nothing is missing in a
pod: the agent, a multiplexer, files, secrets.

### Containers

```yaml
targets:
  api:
    type: docker         # or podman
    container: api
    user: dev
```

The same as a pod, with `docker exec` or `podman exec` carrying the connection.
box enters a container that is running; it neither creates one nor starts a
stopped one, and says `docker start NAME` when that is what is missing. A
container that publishes its SSH port is simply a host:

```yaml
  published:
    host: localhost
    port: 2222
```

OpenSSH checks container and pod host keys. Verify the fingerprint on the
first connection. If the workload is recreated with a new key, verify the
replacement before updating your known hosts entry. For names reused across
clusters or runtimes, set a distinct OpenSSH `HostKeyAlias` in the target's
`ssh` options.

### Deckhouse Virtualization

```yaml
targets:
  dev:
    type: d8
    vm: dev
    namespace: team
    context: staging     # when it is not the kubeconfig's current one
    user: cloud
```

A virtual machine in [Deckhouse Virtualization](https://deckhouse.io/products/virtualization-platform/)
is reached with `d8 v port-forward`, the way `d8 v ssh` does it. It needs the
`d8` program and a kubeconfig where the command runs.

## Through another machine

`kubectl`, `d8` and their credentials do not have to be on your computer. With
`via`, what reaches the machine runs on another target that already has them:

```yaml
targets:
  master-0:
    host: master-0.example.com

  web:
    type: k8s
    pod: web-0
    namespace: team
    via: master-0        # kubectl runs on master-0
```

`box web` goes to `master-0` over ssh and from there into the pod. For a plain
host, `via` makes the other target a jump host. Nothing of yours is left on
the machine in the middle: files,
secrets and the agent go to the target only, and it never gets your agent. A
`context` in such a target is looked up in that machine's kubeconfig.

Each target keeps a connection of its own, so two targets may name the same
machine and reach it two ways.

### As root there

On a cluster master the credentials are usually root's:

```yaml
targets:
  master-0:
    host: master-0.example.com
    sudo: true                            # kubectl and d8 run as root here
    sudo_password: pass show work/sudo    # optional; otherwise box asks
```

The command runs the way `sudo -i` runs it, with root's own home and PATH. The
password is asked for once, only if sudo there wants one, and not at all while
a connection to the target is already open. It travels inside the SSH
connection to sudo's standard input and appears in no command line. A password
sudo refuses is said so: `box: on the way: sudo did not accept the password`.

`sudo` matters only for a command run on the way (`k8s`, `docker`, `d8`); a jump
needs no rights on the machine it passes.

## Sessions

`box TARGET` opens the session `work` on the machine and creates it the first
time; `box TARGET api` does the same with a session called `api`. What holds the
session, so that it outlives the connection, is a multiplexer on the machine:

```yaml
targets:
  server:                # nothing said: tmux if the machine has it, else a shell

  other:
    multiplexer: zellij  # or tmux, herdr, none
    session: main        # instead of "work"
    dir: ~/w             # where it starts

  mine:
    attach: screen -xRR {session}   # a command of your own
```

| `multiplexer` | What runs on the machine |
|---|---|
| left out | `tmux new-session -A -s NAME` where tmux is installed, a login shell where it is not |
| `tmux` | `tmux new-session -A -s NAME` |
| `zellij` | `zellij attach --create NAME` |
| `herdr` | `herdr`; it keeps one session of its own, so there are no names |
| `none` | a login shell |

`attach` is for anything else: the command is run as it is, with `{session}`
replaced by the session's name. Without `{session}` in it there are no names to
give.

Leave the way the multiplexer detaches, `Ctrl-b d` in tmux: the session stays
on the machine and the next `box` shows it again. If nothing answers, `Enter ~
.` makes ssh itself let go. With a plain shell nothing holds the session, and
leaving ends what ran in it.

Everything else box does, the clipboard, screenshots, files, secrets, does not
depend on which of these you use.

### A machine that is not running

box leads to a machine. It does not create one, set one up, start or stop one:
each kind has a tool of its own for that (`limactl`, `docker`, the cluster),
and a machine's life should not hang on the window a session was opened in.

When a machine cannot be reached, box says so, and for the kinds it knows it
names what brings them up. The keys `start` and `stop` and the commands
`box up` and `box down` of earlier versions are gone; a configuration that
still has the keys is told so.

### Several sessions to one machine

box keeps one connection to a machine and everything rides it: the session,
and beside it one command that holds the secrets and variables, one for the
clipboard's images and one for notifications. A server gives a connection a
number of sessions, ten unless it was told otherwise (`MaxSessions` in its
`sshd_config`), so two sessions of box to one machine have room and a third may
not.

The connection is opened first, and that is the one moment box may ask for
your key. What it does beside the session never opens a connection of its own.
When there is no room left, the session still opens, on a connection of its
own, and box says once that it came without the secrets, variables, images and
notifications; nothing asks for your key again and again.

## The clipboard

Set `clipboard_write: true` to let a target put text on your clipboard. A
program can do this during the session without a prompt, so enable it only for
trusted targets. box handles OSC 52 copy requests itself when it has a local
clipboard tool, and otherwise leaves them for the terminal. With the option
off, box drops the OSC 52 requests it recognizes. Keep clipboard reads disabled
in your terminal as well.

For programs running inside tmux, `set -s set-clipboard on` lets programs issue
copy requests. tmux's own copy mode works without it. With `images: true` as
well, box installs remote clipboard tools that can send text back through OSC
52 or the headless Wayland clipboard.

## Screenshots

Set `images: true` on a trusted target to enable this channel. While the
session is open, a remote program can request the current PNG without waiting
for a local paste action. Prefer a file you send explicitly when the remote
program should only see a single image.

Take a screenshot on your computer and press Ctrl+V in a coding agent that
uses `xclip` or `wl-paste` to read images. box puts scripts under those names,
and under `wl-copy`, into `~/.local/bin` on the machine. While a session is open
they ask your computer for the image.

- The image channel offers PNG only. Clipboard text may contain a password.
- **Nothing is replaced.** A tool of your own with one of those names stays.
  Without a session the scripts hand over to the real program, if there is one.
- **A computer someone sits at keeps its clipboard.** A program that has a
  display there (`DISPLAY` or `WAYLAND_DISPLAY`) always gets the real tools,
  session or not. Only what runs without one, which is what you
  start over SSH, is answered from your computer.

The machine needs `bash` 4 or newer (any Linux has it; the bash 3 of macOS is
too old), and `~/.local/bin` on the PATH, where Debian and Ubuntu put it once
the directory exists. A pane opened before that
directory existed has to be opened again.

For a headless target with Python 3, programs such as fx can also paste PNGs
through tmux using OSC 5522. The command that runs in the pane can request
the image with its usual paste shortcut. This works in the tmux session box
opens, in panes with a free `pipe-pane`.

On a headless Linux machine with Python 3, box provides a private Wayland
clipboard and advertises it in the SSH session. Codex can read PNG through
Wayland, and agents such as Qwen Code and Gemini CLI select `wl-paste` based
on the session environment. Text copied through the Wayland clipboard goes
back to your computer when `clipboard_write: true` is set. Launch an agent from a new shell or tmux pane after
connecting with box. An existing graphical display takes precedence.

## A file dropped on the terminal

Set `drop: true` on a trusted target and drag a file onto the terminal window
running `box`: the file goes to the machine, and the path the terminal inserted
becomes the path there. A program inside — an agent, an editor, a shell — opens
the file itself, wherever it runs: in tmux, in a pod, in a VM.

```yaml
targets:
  server:
    drop: true
```

A terminal inserts a dropped path as a bracketed paste, and box catches that
paste before it reaches the session. Nothing happens to text typed by hand or
pasted without bracketed paste: a terminal that does not ask the program for
such a paste cannot drop.

- Where the file goes: the target's [shared folder](#a-shared-folder) when it
  has one, `~/.box/incoming` under the home otherwise. Dropping the same file
  twice names one copy; a different file with the same name gets a number, as
  `report-1.pdf`.
- The path in the paste is written for a shell to read: spaces and other signs
  are escaped with a backslash, as terminals escape dropped paths.
- A pasted text that is nothing but a path of a file here goes the same way:
  the paste does not say whether it came from a drag or from the clipboard.
- A file up to 64 MiB. A larger one stays where it is and the paste goes as it
  came.
- While a file is on its way the keyboard waits: what is typed next arrives
  after the paste. A drop that fails is said in a notification, and the paste
  goes through as the terminal wrote it.

## Notifications

Set `notifications: true` to enable desktop notifications for a target.

A build that finished, a message that arrived: a program says so with
`notify-send`, and on a machine reached over ssh nobody is there to see it. box
puts a script under that name into `~/.local/bin` on the machine, and while a
session is open it shows the notification on your computer instead, with
`osascript` on macOS and your own `notify-send` on Linux.

```sh
make test; notify-send "tests" "done"
```

It does not come through the terminal, so a service with no terminal can say
something too, and neither the terminal nor the multiplexer has to understand
anything.

- **Always under the target's name.** A notification from `vm` reads
  `vm · make`, so nothing a machine says can pass for your computer's own. It
  is text and nothing else: no buttons, no icons, nothing happens on a click.
- **A flood is told as one.** Five are shown at once and one every two seconds
  after that; the rest are counted, "12 notifications more".
- **Nothing is lost while you are away.** Without a session the script hands
  over to the machine's real `notify-send`, if there is one that works.
  Otherwise the notification is kept in the machine's memory, the last hundred,
  and the next session begins with one line: how many there were, and the last
  three.
- **A computer someone sits at keeps its own.** A program that has a display
  there (`DISPLAY` or `WAYLAND_DISPLAY`) always gets the real `notify-send`.
- **Nothing is replaced.** A `notify-send` of your own in `~/.local/bin` stays.
- `notifications: false` in a target keeps box from putting anything there.

The summary, the body, `--app-name` and `--urgency` travel; the other options
of `notify-send` are accepted and ignored. The machine needs `bash` 4 or newer
and `~/.local/bin` on the PATH, as for [screenshots](#screenshots).

## Opening things at home

Use these options on a target you trust. Each option defaults to off.

```yaml
targets:
  vm:
    open: true
    open_ports: true
    receive_files: true
    open_files: true
```

- `open` lets remote programs use `xdg-open` to open HTTP(S) links in your
  local browser, with its normal browser profile.
- `open_ports` also gives those links permission to create loopback forwards.
  This applies to a loopback URL and a loopback OAuth `redirect_uri`. With
  only `open` enabled, configure any required forward in `ports`. If a
  required forward is unavailable, box blocks the link.
- `receive_files` lets remote programs use `xdg-open` to send media and PDFs.
  box checks that the file signature matches its extension, saves it in a
  private cache and prints its path. A file can be up to 32 MiB. The cache holds
  up to 128 MiB and 128 files. box removes files older than a day on the next
  transfer.
- `open_files` also lets remote programs open those saved files in your local
  viewer (`open` on macOS, `xdg-open` on Linux). It requires `receive_files: true`.
  Without it, you open the saved files yourself.

With `open: true`, box sets `BROWSER` to its `xdg-open` script in a new
headless shell or tmux pane when no browser is configured. Start Codex or
another command-line tool in that shell so it inherits the setting.
With an existing pane, use `BROWSER=xdg-open codex` to start Codex with the
opener for that run.

Programs that already have a graphical display on the machine use its own
opener. For example, `glab auth login` can open its sign-in page locally with
`open: true` and forward the callback with `open_ports: true`.

## Ports

A web interface started on the machine listens on the machine's `localhost`,
and your browser is not there. `ports` brings a port of the machine to the
`localhost` of your computer while a session is open:

```yaml
targets:
  dev:
    ports:
      - 3000            # the machine's 3000 on your localhost:3000
      - "8080:80"       # the machine's 80 on your localhost:8080
```

- **Over the connection that is open.** Nothing new is opened to the machine
  and nothing is asked of you; the port is closed again when the session ends.
- **Only on your `localhost`.** Nobody else on your network reaches it.
- **A port that is taken** on your computer is said so, and the session opens
  without it. Ports below 1024 are not yours to give, so the port here is from
  1024 up; the one on the machine may be any.
- With `open: true` and `open_ports: true`, a request to open a loopback
  URL can create its own forward.

## Files kept in step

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
      - ~/.ssh/id_ed25519.pub
      - ~/.ssh/id_ed25519-cert.pub
      - from: ~/.ssh/work_hosts
        to: ~/.ssh/config.d/work
```

An entry is a path under your home, the same on both sides, or `from` and `to`
for a different path there. The files are copied when a session opens and again
within seconds of changing while it is open; one that is not there yet is sent
when it appears. The private key never travels: ssh on the machine pairs the
certificate with the key in your forwarded agent.

Do not list secrets here. A synced file is a file on the machine.

## A shared folder

Sometimes a file just has to get across: a log to read at home, an archive to
unpack there, a build to try. `share` names a folder that is the same on both
sides while a session is open:

```yaml
targets:
  dev:
    share: ~/exchange          # the same path there, or from and to
```

Put a file into it on either side and it is on the other within seconds;
change it or remove it, and the same happens there. It is two ordinary folders
that box compares, not a mount: the machine needs nothing for it but a shell
and GNU `find`, so it works in a pod as on a server.

- Local file operations are confined to the configured share directory.
  Use a dedicated exchange folder on a machine you trust.
- **Changed on both sides at once**, your computer's version stays, and the
  machine's is kept beside it as `NAME.from-TARGET`. Nothing anyone wrote is
  lost; a notification says so.
- **A machine that cannot be reached removes nothing.** A folder that could not
  be read is unknown, not empty.
- **Files, whole.** Each is read into memory to be carried, so one larger than
  256 MiB is left where it is, with a word about it. A remote listing is
  limited to 4 MiB. Empty folders and links do not travel.
- **It stays.** When the session ends the two folders are as they were last
  made equal. This is not for secrets: a shared file is a file on the machine.

The look at the machine is a command every few seconds over the connection
the session already has, and never a new one: a new connection would ask for
your key each time. Of several sessions to one target, one keeps the folder.

## Secrets for the length of a session

A token that a program insists on reading from a file should not stay on the
machine after you leave. `secrets` names the file there and the command on your
computer that prints it, your password manager:

```yaml
targets:
  vm:
    secrets:
      - path: ~/.netrc
        command: pass show work/netrc
      - path: ~/.config/gh/token
        command: gopass show -o gh/token
```

When a session opens, box runs the commands (the store asks for its passphrase
as usual) and puts the results in the machine's memory, never on its disk,
behind a link at the path. They are removed when the session ends, at once if
box is killed, and within half a minute of a connection that went silent. A file
that is already at the path is never replaced. The machine needs `bash`.

A connection also goes silent when your computer sleeps. The machine cannot
tell that from a cable pulled out, so it removes what it holds; when the
computer wakes and the session is still there, box puts everything back within
seconds. To leave it on the machine through the silence instead, until the
session itself ends:

```yaml
targets:
  vm:
    on_silence: keep       # the default is clear
```

This is a trade: with `keep`, a machine you lost contact with holds your
secrets for as long as the connection takes to notice it is dead. It applies
to the [environment variables](#environment-variables) as well.

While the session is open, anything running as you on the machine can read
them. That is what a session is; the point is that nothing is left after it.

## Environment variables

Some programs take their key from the environment and nowhere else. `env` names
the variables: a value as it is, or the command on your computer that prints it.

```yaml
targets:
  vm:
    env:
      - name: LOOP_SERVER
        value: https://chat.example.org
      - name: LOOP_TOKEN
        command: pass show work/loop
```

On the machine, add one line to `~/.bashrc` or `~/.zshrc`:

```sh
eval "$(box-env --hook)"
```

Every shell then has the variables while a session is open. The shell looks
again before each command: after you leave, or after the connection dies, the
next command in any pane a multiplexer kept alive no longer has them; when you
come back they return, with new values if those changed. The looking starts no
programs, so it costs nothing.

In bash this takes the `DEBUG` trap. If something of yours already has it, box
leaves it alone and looks before each prompt only: the first command after a
session came or went then still sees the old state.

A variable cannot be taken back from a program that is already running: what
you started keeps its copy until it exits. That is why box does not put the
variables into the session itself, where a multiplexer would keep them for
days. They are a file in the machine's memory, held exactly as a
[secret](#secrets-for-the-length-of-a-session) is, and the shells follow it.

To give them to one program and nothing else, leave the line out and start the
program through `box-env`. This also works where there is no shell, in a
systemd unit or an editor's task:

```sh
box-env loop-tui
```

box puts `box-env` in `~/.local/bin` on the machine; that directory has to be on
the `PATH` there.

## The SSH agent

```yaml
targets:
  vm:
    agent: true          # forward the agent for this target
```

Agent forwarding is off unless `agent: true` is set. With forwarding enabled,
the remote account and administrators of the machine can ask your agent to
authenticate with keys loaded locally. Load a dedicated identity with
confirmation (`ssh-add -c`) or destination restrictions (`ssh-add -h`) if
your workflow needs forwarding.

## Every key

| Key | What it does |
|---|---|
| `type` | `ssh` (the default), `lima`, `k8s`, `docker`, `podman` or `d8` |
| `host`, `user`, `port` | where ssh goes; `host` defaults to the target's name |
| `instance` | the Lima VM; `default` when left out |
| `pod`, `namespace`, `container`, `context` | the pod for `k8s` |
| `container`, `user` | the container for `docker` and `podman` |
| `vm`, `namespace`, `context` | the virtual machine for `d8` |
| `via` | another target to go through |
| `sudo`, `sudo_password` | on a target used in `via`: run the command there as root; the command here that prints the password |
| `multiplexer`, `attach` | what holds the session: `tmux`, `zellij`, `herdr`, `none`, or a command of your own |
| `session`, `dir` | the session's name (`work`) and where it starts |
| `agent` | `true` forwards the SSH agent |
| `images` | `true` lets programs on the machine read your clipboard image |
| `clipboard_write` | `true` lets programs on the machine write text to your clipboard |
| `notifications` | `true` enables desktop notifications |
| `open` | `true` lets programs on the machine open HTTP(S) addresses in your browser |
| `open_ports` | `true` lets those links create loopback port forwards |
| `receive_files` | `true` lets programs on the machine send media files to a local cache |
| `drop` | `true` puts a file dragged onto the terminal on the machine and types its path there |
| `ports` | ports of the machine that answer on your `localhost`: a number, or `"here:there"` |
| `sync` | files kept the same on the machine |
| `share` | a folder kept the same on both sides, both ways |
| `secrets` | files on the machine for the length of a session |
| `on_silence` | `keep` to leave secrets and variables on the machine while the connection is silent; `clear` (the default) removes and restores them |
| `env` | variables for programs started with `box-env` |
| `ssh` | extra arguments for ssh |
