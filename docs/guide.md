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

The host key of a pod or a container is not checked: it changes whenever the
container is made again, and the way to it, the Docker socket or the cluster's
API, already says whose it is.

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

A program on a remote machine has one way to reach your clipboard: it prints an
escape sequence (OSC 52) and hopes the terminal understands. Some terminals do.
Terminal.app does not, and the text is lost without a word.

box stands between ssh and your terminal and reads the stream itself. A copy
request is taken out and handed to `pbcopy`, `wl-copy` or `xclip`; everything
else passes through byte for byte.

- The machine may **write** your clipboard. A request to **read** it is dropped:
  the answer would be your clipboard typed into the remote machine.
- Where your computer has no clipboard, requests are left in the stream for the
  terminal.

Nothing is installed on the machine for this. One thing is needed there: a
multiplexer has to let a program's copy request through to the terminal. In
tmux that is `set -s set-clipboard on` in the machine's `tmux.conf`; tmux's own
copy mode works without it.

To copy from a command line on the machine, pipe into the tool you would use at
home; no arguments are needed:

```sh
kubectl get pod web -o yaml | xclip
wl-copy "some text"
```

Under those names are the scripts box puts on the machine for
[screenshots](#screenshots), and they send the text home the same way.

## Screenshots

Take a screenshot on your computer and press Ctrl+V in a coding agent that
uses `xclip` or `wl-paste` to read images. box puts scripts under those names,
and under `wl-copy`, into `~/.local/bin` on the machine. While a session is open
they ask your computer for the image.

- **Only images, only when asked.** The text on your clipboard is never given
  to the machine, whatever it asks for: it may be a password.
- **Nothing is replaced.** A tool of your own with one of those names stays.
  Without a session the scripts hand over to the real program, if there is one.
- **A computer someone sits at keeps its clipboard.** A program that has a
  display there (`DISPLAY` or `WAYLAND_DISPLAY`) always gets the real tools,
  session or not. Only what runs without one, which is what you
  start over SSH, is answered from your computer.
- Use `images: false` to disable the clipboard channel for a target.

The machine needs `bash` 4 or newer (any Linux has it; the bash 3 of macOS is
too old), and `~/.local/bin` on the PATH, where Debian and Ubuntu put it once
the directory exists. A pane opened before that
directory existed has to be opened again.

On a headless Linux machine with Python 3, box provides a private Wayland
clipboard and advertises it in the SSH session. Codex can read PNG through
Wayland, and agents such as Qwen Code and Gemini CLI select `wl-paste` based
on the session environment. Text copied through the Wayland clipboard goes
back to your computer. Launch an agent from a new shell or tmux pane after
connecting with box. An existing graphical display takes precedence.

## Notifications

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

A program on the machine that wants something opened runs `xdg-open`: a link in
a chat, the page a command-line tool asks you to sign in on, a photo somebody
sent. There is no browser there and no screen. For a target that says so, box
puts a script under that name on the machine, and the thing opens on your
computer:

```yaml
targets:
  vm:
    open: true
```

- **A web address** opens in your browser. `http` and `https`, nothing else.
- **A picture, a film, a recording, a PDF** is sent to your computer and
  opened with what shows such files there. It is kept in your cache directory
  for a day. Up to 2 GB.

It is off unless asked for, because it is a real permission: whatever runs on
that machine can then open a page in the browser where you are signed in to
everything, and hand a file to your viewers. Give it to machines you trust.

- **Nothing that runs.** A script, a program, an HTML page, a file that starts
  a program of your computer: none of these is taken, whatever its name says on
  the machine. box decides by its own list and does not take the machine's
  word, and the file is kept under a name and in a place box chose.
- **Only during a session.** Without one the script hands over to the
  machine's real `xdg-open`, if there is one; nothing is kept for later.
- **Not a flood.** Three at once, and one more every five seconds.
- **A computer someone sits at keeps its own.** A program that has a display
  there gets the real `xdg-open`, and so does anything box does not open.

- **A page on the machine itself comes with its port.** An address on
  `localhost` is the machine's own, and your browser would look for it on your
  computer. box brings that [port](#ports) here first, and the same for a page
  that says where to come back to: the sign-in of a command-line tool opens a
  page elsewhere with `redirect_uri=http://localhost:7171/...` in it, and the
  way back then works. So `glab auth login` on the machine finishes in the
  browser on your desk.

It travels the same way as [notifications](#notifications), and needs the same
of the machine.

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
- **Without listing them:** with `open: true`, `xdg-open http://localhost:3000`
  on the machine brings the port and opens the page in one go.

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

- **Only this folder.** Nothing outside it is read or written on either side.
- **Changed on both sides at once**, your computer's version stays, and the
  machine's is kept beside it as `NAME.from-TARGET`. Nothing anyone wrote is
  lost; a notification says so.
- **A machine that cannot be reached removes nothing.** A folder that could not
  be read is unknown, not empty.
- **Files, whole.** Each is read into memory to be carried, so one larger than
  256 MiB is left where it is, with a word about it. Empty folders and links do
  not travel.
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
    agent: true          # forward it; false forbids; unset leaves it to ssh
```

With the agent forwarded, Git and ssh on the machine sign with the key that
stays on your computer. Whoever is root on the machine can ask your agent for
signatures while you are connected; an agent that confirms every use
(`ssh-add -c`) shows you each request.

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
| `agent` | `true` forwards the SSH agent, `false` forbids it |
| `images` | `false` to keep box's `xclip`, `wl-paste` and `wl-copy` off the machine |
| `notifications` | `false` to keep box's `notify-send` off the machine |
| `open` | `true` to let programs on the machine open web addresses and media files on your computer |
| `ports` | ports of the machine that answer on your `localhost`: a number, or `"here:there"` |
| `sync` | files kept the same on the machine |
| `share` | a folder kept the same on both sides, both ways |
| `secrets` | files on the machine for the length of a session |
| `on_silence` | `keep` to leave secrets and variables on the machine while the connection is silent; `clear` (the default) removes and restores them |
| `env` | variables for programs started with `box-env` |
| `ssh` | extra arguments for ssh |
