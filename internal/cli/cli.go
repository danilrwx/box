// Package cli is the command surface of box.
package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	ucli "github.com/urfave/cli/v3"

	"github.com/danilrwx/box/internal/clipboard"
	"github.com/danilrwx/box/internal/config"
	"github.com/danilrwx/box/internal/drop"
	"github.com/danilrwx/box/internal/env"
	"github.com/danilrwx/box/internal/notify"
	"github.com/danilrwx/box/internal/osc"
	"github.com/danilrwx/box/internal/paste"
	"github.com/danilrwx/box/internal/ssh"
	"github.com/danilrwx/box/internal/term"
	"github.com/danilrwx/box/internal/version"
)

// secretIdle is how long a secret outlives a connection that went silent.
const secretIdle = 30 * time.Second

// silence is how long the machine waits on a silent line before it removes
// what box holds there; zero for a target that says to keep it.
func silence(m config.Machine) time.Duration {
	if m.KeepOnSilence {
		return 0
	}

	return secretIdle
}

// App is box with its edges to the world exposed, so tests can stand in for
// them.
type App struct {
	Stdout, Stderr io.Writer
	Getenv         func(string) string
	LookPath       func(string) (string, error)
	GOOS           string

	// Attach runs the command argv on the terminal and returns its exit code. Every
	// clipboard request in its output goes to onCopy; input, when not nil, stands
	// between the keyboard and the command and returns what the command reads.
	Attach func(argv []string, onCopy func(text []byte) bool, input func(io.Writer) io.Writer) (int, error)
	// WriteFile replaces a file of this computer, whole or not at all.
	WriteFile func(path string, content []byte) error
	// Push runs the command argv with content on its standard input and
	// returns what it printed.
	Push func(argv []string, content []byte) ([]byte, error)
	// Output runs the command argv and returns what it printed.
	Output func(argv []string, limit int) ([]byte, error)
	// ReadFile reads a file of this computer.
	ReadFile func(path string) ([]byte, error)
	// SyncEvery is how often the sync files are looked at during a session.
	SyncEvery time.Duration
	// Secret runs a command of this computer for a secret's content.
	Secret func(command string) ([]byte, error)
	// Hold keeps the contents on the machine with the command argv, one keeper
	// for them all, until release is called. refused are the numbers of those
	// the machine would not take.
	Hold func(argv []string, contents [][]byte) (release func(), refused []int, err error)
	// Reach makes sure the shared connection to the machine is open: check asks
	// whether it is, open opens it, and may ask for a key or a password.
	Reach func(check, open []string) error
	// Paste runs the machine's end of the image channel with the command argv
	// and answers it from images until release is called. A startup error can
	// accompany a release function when retries are scheduled.
	Paste func(argv []string, images paste.Clipboard, copyText func([]byte) bool) (release func(), err error)
	// Images reads the image on this computer's clipboard; nil when it cannot.
	Images paste.Clipboard
	// Notify runs the machine's end of the channel home with the command argv
	// and does what it asks of home until release is called. A startup error can
	// accompany a release function when retries are scheduled.
	Notify func(argv []string, home notify.Home) (release func(), err error)
	// Show puts a notification of the target on this computer's screen; nil
	// when it cannot.
	Show func(target string, notice notify.Notice)
	// Open opens a web address in this computer's browser; nil when it cannot.
	Open func(address string)
	// File saves a media file that the machine sent and returns its local path.
	// It returns an empty path if the file could not be saved.
	File func(name string, content io.Reader) string
	// OpenFile opens a saved file in this computer's viewer.
	OpenFile func(path string) error
	// Probe runs the command argv for its exit code.
	Probe func(argv []string) error
	// Password asks for a line in the terminal without showing it.
	Password func(prompt string) ([]byte, error)
	// Setenv changes the environment that ssh will inherit.
	Setenv func(key, value string) error
	// Proxy runs a command with the password as the first line of its input.
	Proxy func(argv []string, password string) (int, error)
	// Exe is the path of this program.
	Exe string
	// Mkdir makes a private directory of this computer, parents included.
	Mkdir func(path string) error

	// code is what the session on the machine exited with.
	code int
	// full is set once a connection with no room left has been said so.
	full bool
}

// Main runs box for the real world and returns the exit code.
func Main() int {
	exe, err := os.Executable()
	if err != nil {
		exe = "box"
	}

	app := &App{
		Exe:      exe,
		Paste:    pasteChannel,
		Notify:   notifyChannel,
		Show:     shower(runtime.GOOS, exec.LookPath),
		Open:     browser(runtime.GOOS, exec.LookPath),
		File:     mediaReceiver(os.UserCacheDir, os.Stderr),
		OpenFile: desktopOpener(runtime.GOOS, exec.LookPath),
		Mkdir:    func(path string) error { return os.MkdirAll(path, 0o700) },
		Probe:    probe,
		Password: password,
		Setenv:   os.Setenv,
		Proxy: func(argv []string, password string) (int, error) {
			return proxy(argv, password, os.Stdin, os.Stdout, terminal())
		},
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		Getenv:    os.Getenv,
		LookPath:  exec.LookPath,
		GOOS:      runtime.GOOS,
		Attach:    attach,
		Push:      push,
		Output:    output,
		ReadFile:  os.ReadFile,
		WriteFile: replaceFile,

		SyncEvery: 3 * time.Second,
		Secret:    secret,
		Hold: func(argv []string, contents [][]byte) (func(), []int, error) {
			start := func(ctx context.Context) *exec.Cmd { return exec.CommandContext(ctx, argv[0], argv[1:]...) }

			return hold(start, contents, secretIdle/3)
		},
		Reach: reach,
	}

	// A nil pointer in an interface is not nil: leave the field empty instead.
	if images := clipboard.NewImages(runtime.GOOS, os.Getenv, exec.LookPath); images != nil {
		app.Images = images
	}

	return app.Run(os.Args[1:])
}

// Run executes one command line.
func (a *App) Run(args []string) int {
	a.code, a.full = 0, false

	if err := a.command().Run(context.Background(), append([]string{"box"}, args...)); err != nil {
		fmt.Fprintf(a.Stderr, "box: %v\n", err)

		return 1
	}

	return a.code
}

// command describes box to urfave/cli. A word that is not one of the commands
// below is a target: that is the root action.
func (a *App) command() *ucli.Command {
	path, _ := config.Path(a.Getenv)

	// up and down were commands of an earlier box. They still answer, to say so.
	gone := func(name string) *ucli.Command {
		return &ucli.Command{
			Name:            name,
			Hidden:          true,
			SkipFlagParsing: true,
			Action: func(_ context.Context, cmd *ucli.Command) error {
				return a.power(name, cmd.Args().Slice())
			},
		}
	}

	return &ucli.Command{
		Name:      "box",
		Usage:     "one command to the machine you work on",
		UsageText: "box [TARGET [SESSION]]\nbox COMMAND",
		Description: "box attaches to your session on a machine and brings what you copy there\n" +
			"to this computer's clipboard. A TARGET is described in " + path + ",\n" +
			"or is any host ssh knows.",
		Version:               version.Version,
		Writer:                a.Stdout,
		ErrWriter:             a.Stderr,
		EnableShellCompletion: true,
		// The first word is a command or a target. The library's own root
		// completion reads os.Args; this one only needs the command tree.
		ShellComplete: func(ctx context.Context, cmd *ucli.Command) {
			for _, sub := range cmd.Commands {
				if !sub.Hidden {
					fmt.Fprintln(a.Stdout, sub.Name)
				}
			}

			a.completeTargets(ctx, cmd)
		},
		// An error is ours to print and to turn into an exit code.
		ExitErrHandler: func(context.Context, *ucli.Command, error) {},
		OnUsageError: func(_ context.Context, _ *ucli.Command, err error, _ bool) error {
			return err
		},
		Action: func(_ context.Context, cmd *ucli.Command) error {
			return a.session(cmd.Args().Slice())
		},
		Commands: []*ucli.Command{
			{
				Name:    "ls",
				Aliases: []string{"list"},
				Usage:   "the configured targets",
				Action: func(_ context.Context, cmd *ucli.Command) error {
					return a.list(cmd.Args().Slice())
				},
			},
			{
				Name:          "default",
				Usage:         "show the target of a bare \"box\", or make TARGET that",
				ArgsUsage:     "[TARGET]",
				ShellComplete: a.completeTargets,
				Action: func(_ context.Context, cmd *ucli.Command) error {
					return a.fallback(cmd.Args().Slice())
				},
			},
			gone("up"),
			gone("down"),
			{
				// What ssh runs for a target behind sudo; not for people.
				Name:            "_proxy",
				Hidden:          true,
				SkipFlagParsing: true,
				Action: func(_ context.Context, cmd *ucli.Command) (err error) {
					a.code, err = a.Proxy(cmd.Args().Slice(), a.Getenv(config.SudoPasswordEnv))

					return err
				},
			},
			{
				Name:  "version",
				Usage: "the version of box",
				Action: func(context.Context, *ucli.Command) error {
					fmt.Fprintln(a.Stdout, "box", version.Version)

					return nil
				},
			},
		},
	}
}

// file reads the configuration.
func (a *App) file() (*config.File, string, error) {
	path, err := config.Path(a.Getenv)
	if err != nil {
		return nil, "", err
	}

	file, err := load(path)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}

	return file, path, nil
}

// completeTargets offers the configured targets to the shell.
func (a *App) completeTargets(context.Context, *ucli.Command) {
	file, _, err := a.file()
	if err != nil {
		return
	}

	for _, name := range file.Names() {
		fmt.Fprintln(a.Stdout, name)
	}
}

// load treats a missing file as an empty one: box works before it is configured.
func load(path string) (*config.File, error) {
	file, err := config.Load(path)
	if errors.Is(err, fs.ErrNotExist) {
		return config.Parse("")
	}

	return file, err
}

func (a *App) list(args []string) error {
	if len(args) > 0 {
		return errors.New("ls takes no arguments")
	}

	file, _, err := a.file()
	if err != nil {
		return err
	}

	fallback, _ := file.DefaultName()

	table := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(table, "  TARGET\tTYPE\tMACHINE")

	for _, name := range file.Names() {
		machine, err := file.Machine(name)
		if err != nil {
			return err
		}

		mark := " "
		if name == fallback {
			mark = "*"
		}

		fmt.Fprintf(table, "%s %s\t%s\t%s\n", mark, name, machine.Type, machine.Label)
	}

	return table.Flush()
}

// fallback shows the target a bare "box" goes to, or makes another one that.
func (a *App) fallback(args []string) error {
	if len(args) > 1 {
		return errors.New("usage: box default [TARGET]")
	}

	file, path, err := a.file()
	if err != nil {
		return err
	}

	if len(args) == 0 {
		name, err := file.DefaultName()
		if err != nil {
			return err
		}

		fmt.Fprintln(a.Stdout, name)

		return nil
	}

	// As config.Load reads it: the file itself, not what a session syncs.
	text, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	changed, err := config.WithDefault(string(text), args[0])
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}

	return a.WriteFile(path, []byte(changed))
}

// power answers "box up" and "box down", which an earlier box had: it does not
// bring machines up or down any more, and says what does where it knows.
func (a *App) power(command string, args []string) error {
	said := fmt.Sprintf("box does not bring machines %s any more: it leads to a machine and leaves its life to the tool that owns it", command)

	if len(args) != 1 {
		return errors.New(said)
	}

	file, _, err := a.file()
	if err != nil {
		return errors.New(said)
	}

	if machine, err := file.Machine(args[0]); err == nil && machine.Up != "" && command == "up" {
		said += "; for " + strconv.Quote(machine.Name) + " that is: " + machine.Up
	}

	return errors.New(said)
}

func (a *App) session(args []string) error {
	if len(args) > 2 {
		return errors.New("usage: box [TARGET [SESSION]]")
	}

	file, path, err := a.file()
	if err != nil {
		return err
	}

	var name string

	if len(args) > 0 {
		name = args[0]
	} else if name, err = file.DefaultName(); err != nil {
		return fmt.Errorf("%w\n\nTry \"box HOST\" with a host from ~/.ssh/config, or describe targets in %s", err, path)
	}

	machine, err := file.Machine(name)
	if err != nil {
		return err
	}

	session := machine.Session

	if len(args) == 2 {
		if !machine.Named() {
			return fmt.Errorf("target %q has no sessions to name (multiplexer: %s)", name, machine.Multiplexer)
		}

		if session = args[1]; !config.ValidSession(session) {
			return fmt.Errorf("session %q: letters, digits, - and _", session)
		}
	}

	// The shared connection's socket lives in ~/.ssh; ssh does not make it.
	if machine.Multiplex {
		if err := a.Mkdir(filepath.Join(a.Getenv("HOME"), ".ssh")); err != nil {
			return err
		}
	}

	if machine.Sudo != nil {
		forget, err := a.sudo(machine)
		if err != nil {
			return err
		}

		defer forget()
	}

	// The connection first, and it alone may ask for a key or a password.
	// Everything box does beside the session rides it and asks for nothing: a
	// machine that has no room for one more command says so in silence, not
	// with a question on the screen for each.
	here := a.Getenv("HOME")
	if err := a.Reach(ssh.Check(machine, here), ssh.Open(machine, here)); err != nil {
		// box does not bring a machine up; it can say what does.
		if machine.Up != "" {
			return fmt.Errorf("connecting to %q: %w\n\nIf it is not running, bring it up first: %s", name, err, machine.Up)
		}

		return fmt.Errorf("connecting to %q: %w", name, err)
	}

	if len(machine.Sync) > 0 {
		files := a.syncer(machine)

		// Before the session: a problem can still be said out loud.
		if err := files.once(); err != nil {
			a.beside(machine, "files kept in step", err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})

		go func() {
			defer close(done)

			files.watch(ctx, a.SyncEvery)
		}()

		defer func() {
			cancel()
			<-done
		}()
	}

	// The folder is kept by one session at a time, and only over the connection
	// the session opens: the first look comes once that is there.
	if machine.Share != nil && !machine.Multiplex {
		fmt.Fprintf(a.Stderr, "box: the shared folder needs the connection to %q to be a shared one; it is not kept\n", machine.Name)
	} else if machine.Share != nil {
		if release := shareLock(machine.Name); release != nil {
			defer release()

			folder := a.sharer(machine)
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})

			go func() {
				defer close(done)

				watchShare(ctx, folder, a.SyncEvery)
			}()

			defer func() {
				cancel()
				<-done
			}()
		}
	}

	// Secrets and variables are asked for here and held there, by one keeper,
	// until this function returns.
	var (
		kept     []ssh.Kept
		contents [][]byte
		names    []string
	)

	for _, item := range machine.Secrets {
		content, err := a.Secret(item.Command)
		if err != nil {
			fmt.Fprintf(a.Stderr, "box: secret ~/%s: %v\n", item.Path, err)

			continue
		}

		kept = append(kept, ssh.Kept{Rel: item.Path, Size: len(content)})
		contents = append(contents, content)
		names = append(names, "secret ~/"+item.Path)
	}

	if len(machine.Env) > 0 {
		content := a.variables(machine)

		kept = append(kept, ssh.Kept{Rel: env.File, Size: len(content)})
		contents = append(contents, content)
		names = append(names, "env")
	}

	if len(kept) > 0 {
		argv := ssh.Riding(ssh.Keep(machine, a.Getenv("HOME"), kept, silence(machine)))

		release, refused, err := a.Hold(argv, contents)
		if err != nil {
			a.beside(machine, "secrets and variables", err)
		} else {
			defer release()
		}

		for _, n := range refused {
			if n >= 0 && n < len(names) {
				fmt.Fprintf(a.Stderr, "box: %s: there is a file at ~/%s already; box will not replace it\n", names[n], kept[n].Rel)
			}
		}
	}

	// Images from this clipboard, for as long as the session lasts. Not being
	// able to is no reason not to open it.
	var copyText func([]byte) bool
	if machine.ClipboardWrite {
		copyText = a.copier()
	}

	clipboardEnabled := machine.Images && a.Images != nil
	if clipboardEnabled {
		tmuxSession := ""
		if machine.Multiplexer == config.Auto || machine.Multiplexer == "tmux" {
			tmuxSession = session
		}

		argv := ssh.Riding(ssh.Paste(machine, a.Getenv("HOME"), paste.Server(secretIdle, tmuxSession)))

		release, err := a.Paste(argv, a.Images, copyText)
		if release != nil {
			defer release()
		}

		if err != nil {
			a.beside(machine, "images from the clipboard", err)
		}
	}

	// What programs on the machine have for the one sitting here: something to
	// say, on this screen and under the target's name, and for a target that
	// was allowed it, a page or a picture to open.
	var home notify.Home

	if machine.Notifications && a.Show != nil {
		home.Show = func(notice notify.Notice) { a.Show(machine.Name, notice) }
	}

	// The machine's ports that answer on this computer's localhost: those the
	// target lists, from the start.
	brought := a.ports(machine)
	defer brought.close()

	for _, port := range machine.Ports {
		if err := brought.bring(port.Here, port.There); err != nil {
			fmt.Fprintf(a.Stderr, "box: port %d: %v\n", port.Here, err)
		}
	}

	if machine.ReceiveFiles && a.File != nil {
		home.File = func(name string, content io.Reader) {
			path := a.File(name, content)
			if path == "" || !machine.OpenFiles || a.OpenFile == nil {
				return
			}

			if err := a.OpenFile(path); err != nil {
				fmt.Fprintf(a.Stderr, "box: could not open %q: %v\r\n", path, err)
			}
		}
	}

	if machine.Open && a.Open != nil {
		home.Open = func(address string) {
			ports, err := loopbackPorts(address)
			if err == nil {
				for _, port := range ports {
					if !machine.OpenPorts && !brought.has(port) {
						err = fmt.Errorf("local port %d is not forwarded for this target", port)
						break
					}

					if machine.OpenPorts {
						err = brought.bring(port, port)
						if err != nil {
							break
						}
					}
				}
			}

			if err != nil {
				if a.Show != nil {
					a.Show(machine.Name, notify.Notice{Urgency: "normal", App: "box", Title: "Link blocked", Body: err.Error()})
				}

				return
			}

			a.Open(address)
		}
	}

	if home.Show != nil || home.Open != nil || home.File != nil {
		argv := ssh.Riding(ssh.Notify(machine, a.Getenv("HOME"), notify.Server(secretIdle, home.Show != nil, home.Open != nil, home.File != nil)))

		release, err := a.Notify(argv, home)
		if release != nil {
			defer release()
		}

		if err != nil {
			a.beside(machine, "notifications and opening", err)
		}
	}

	// A file dragged onto the terminal: the terminal inserts its local path,
	// and the machine gets the file and its path there.
	var typed func(io.Writer) io.Writer

	if machine.Drop {
		keep := a.dropper(machine)
		failed := func(err error) {
			if a.Show != nil {
				a.Show(machine.Name, notify.Notice{Urgency: "normal", App: "box", Title: "Drop failed", Body: err.Error()})
			}
		}
		typed = func(w io.Writer) io.Writer { return drop.NewFilter(w, keep, failed) }
	}

	a.code, err = a.Attach(ssh.Attach(machine, a.Getenv("HOME"), session, clipboardEnabled, home.Open != nil), copyText, typed)

	return err
}

// copier puts what the machine copies on this computer's clipboard. Without a
// clipboard here it declines, and the request goes on to the terminal.
func (a *App) copier() func([]byte) bool {
	argv := clipboard.Command(a.GOOS, a.Getenv, a.LookPath)
	if argv == nil {
		return func([]byte) bool { return false }
	}

	return func(text []byte) bool {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		return clipboard.Write(ctx, argv, text) == nil
	}
}

func attach(argv []string, onCopy func([]byte) bool, input func(io.Writer) io.Writer) (int, error) {
	var filters []*osc.Filter

	code, err := term.Run(exec.Command(argv[0], argv[1:]...), os.Stdin, os.Stdout, func(w io.Writer) io.Writer {
		filter := osc.NewFilter(w, onCopy)
		filters = append(filters, filter)

		return filter
	}, input)

	for _, filter := range filters {
		_ = filter.Flush()
	}

	return code, err
}

// beside says that something box does beside the session could not be done.
// A connection with no room left says so for each thing asked of it, in ssh's
// own words; that is told once and plainly, and the session opens without
// them.
func (a *App) beside(machine config.Machine, what string, err error) {
	if !strings.Contains(err.Error(), "refused by peer") {
		fmt.Fprintf(a.Stderr, "box: %s: %v\n", what, err)

		return
	}

	if a.full {
		return
	}

	a.full = true

	fmt.Fprintf(a.Stderr, "box: the connection to %q has no room for more: a server gives one connection a number of sessions, "+
		"and the sessions open to this machine have them all. This one opens without what box brings beside it "+
		"(secrets, variables, the clipboard's images, notifications); close another and open it again to have them.\n", machine.Name)
}

// reach opens the shared connection unless it is open. What ssh has to say or
// to ask goes to the terminal.
func reach(check, open []string) error {
	if probe(check) == nil {
		return nil
	}

	cmd := exec.Command(open[0], open[1:]...)
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr

	return cmd.Run()
}

const commandTimeout = 2 * time.Minute

// commandOutput caps data from remote commands and keeps only a short diagnostic.
func commandOutput(argv []string, input io.Reader, limit int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Stdin = input
	cmd.WaitDelay = time.Second

	var stdout, stderr bytes.Buffer

	exceeded := false
	cmd.Stdout = writerFunc(func(data []byte) (int, error) {
		if len(data) > limit-stdout.Len() {
			exceeded = true

			cancel()

			return 0, errors.New("the machine exceeded the output limit")
		}

		return stdout.Write(data)
	})
	cmd.Stderr = diagnosticWriter(&stderr)

	err := cmd.Run()
	switch {
	case exceeded:
		return nil, errors.New("the machine exceeded the output limit")
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case err != nil:
		return nil, fmt.Errorf("%w: %q", err, firstLine(stderr.String(), "no word of why"))
	default:
		return stdout.Bytes(), nil
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(data []byte) (int, error) { return f(data) }

func diagnosticWriter(buffer *bytes.Buffer) io.Writer {
	return writerFunc(func(data []byte) (int, error) {
		_, _ = buffer.Write(data[:min(len(data), 4096-buffer.Len())])
		return len(data), nil
	})
}

func output(argv []string, limit int) ([]byte, error) {
	return commandOutput(argv, nil, limit)
}

func push(argv []string, content []byte) ([]byte, error) {
	return commandOutput(argv, bytes.NewReader(content), 4096)
}

// replaceFile writes content beside path and moves it into place, with the
// mode the file had.
func replaceFile(path string, content []byte) error {
	mode := fs.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}

	// Through a link too: a configuration kept in another place stays a link.
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".box-*")
	if err != nil {
		return err
	}

	// Gone already when the rename worked.
	defer func() { _ = os.Remove(tmp.Name()) }()

	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()

		return err
	}

	if err := tmp.Close(); err != nil {
		return err
	}

	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}

	return os.Rename(tmp.Name(), path)
}
