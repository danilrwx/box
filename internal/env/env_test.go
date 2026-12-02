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

package env_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/danilrwx/box/internal/env"
)

// machine is a home with box-env in it, and the variables if given.
func machine(t *testing.T, vars []env.Var) (home, wrapper string) {
	t.Helper()

	home = t.TempDir()
	wrapper = filepath.Join(home, env.Wrapper)

	for _, dir := range []string{filepath.Dir(wrapper), filepath.Dir(filepath.Join(home, env.File))} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.WriteFile(wrapper, []byte(env.Script), 0o755); err != nil { //nolint:gosec // a script must be executable
		t.Fatal(err)
	}

	if vars != nil {
		if err := os.WriteFile(filepath.Join(home, env.File), env.Render("s0", vars), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return home, wrapper
}

func run(t *testing.T, home string, argv ...string) string {
	t.Helper()

	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "OTHER=kept"}

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%q: %v: %s", argv, err, out)
	}

	return string(out)
}

// Whatever is in a value, the program gets exactly that.
func TestAProgramGetsTheVariables(t *testing.T) {
	vars := []env.Var{
		{Name: "LOOP_SERVER", Value: "https://chat.example.org"},
		{Name: "LOOP_TOKEN", Value: `it's "quoted" $HOME; rm -rf / \ and more`},
		{Name: "TWO_LINES", Value: "first\nsecond"},
		{Name: "EMPTY", Value: ""},
	}

	home, wrapper := machine(t, vars)

	for _, v := range vars {
		got := run(t, home, wrapper, "sh", "-c", `printf %s "$`+v.Name+`"`)
		if got != v.Value {
			t.Errorf("%s reached the program as %q, want %q", v.Name, got, v.Value)
		}
	}

	// Its own environment and its arguments are untouched.
	if got := run(t, home, wrapper, "sh", "-c", `printf '%s|%s|%s' "$OTHER" "$1" "$2"`, "sh", "one arg", "two"); got != "kept|one arg|two" {
		t.Errorf("the program saw %q", got)
	}
}

// For a shell that wants them all: eval "$(box-env)".
func TestAShellCanTakeThemAll(t *testing.T) {
	home, wrapper := machine(t, []env.Var{{Name: "A", Value: "it's"}, {Name: "B", Value: "x y"}})

	got := run(t, home, "sh", "-c", `eval "$("$0")"; printf '%s|%s' "$A" "$B"`, wrapper)
	if got != "it's|x y" {
		t.Errorf("the shell got %q", got)
	}
}

// Without a session there is nothing to give, and nothing to complain of.
func TestWithoutASession(t *testing.T) {
	home, wrapper := machine(t, nil)

	if got := run(t, home, wrapper, "sh", "-c", `printf '%s' "${LOOP_TOKEN-unset}"`); got != "unset" {
		t.Errorf("a variable came from nowhere: %q", got)
	}

	if got := run(t, home, wrapper); got != "" {
		t.Errorf("box-env printed %q", got)
	}
}

func TestRenderIsOneLineForEach(t *testing.T) {
	got := string(env.Render("s0", []env.Var{{Name: "A", Value: "1"}, {Name: "B", Value: "2"}}))
	if got != "# box: s0 A B\nexport A='1'\nexport B='2'\n" {
		t.Errorf("Render = %q", got)
	}
}

// A shell with the hook has the variables while the file is there, takes new
// ones when another session brings them, and drops them when it is gone. What
// the last command returned is still there for the prompt to show.
func TestTheHookFollowsTheSession(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skip(shell + " is not installed")
			}

			home, wrapper := machine(t, nil)
			file := filepath.Join(home, env.File)

			// A session's file is a link into memory, new for each session.
			session := func(n string, vars []env.Var) string {
				mem := filepath.Join(home, "mem"+n)
				if err := os.WriteFile(mem, env.Render("s"+n, vars), 0o600); err != nil {
					t.Fatal(err)
				}

				return "ln -sfn " + mem + " " + file + "\n"
			}

			show := `printf '%s|%s|%s\n' "${A-unset}" "${B-unset}" "${MINE-unset}"` + "\n"
			// prompt is what the shell does before a prompt, here by hand.
			// zsh looks before a command only when a person types it; here the
			// test does the looking. bash looks before every command by itself.
			prompt := "_box_env\n"
			if shell == "bash" {
				prompt = ""
			}

			script := "MINE=kept\n" +
				`eval "$(` + wrapper + ` --hook)"` + "\n" + show +
				session("1", []env.Var{{Name: "A", Value: "it's one"}, {Name: "B", Value: "two\nlines"}}) + prompt + show +
				session("2", []env.Var{{Name: "A", Value: "again"}}) + prompt + show +
				"rm " + file + "\n" + prompt + show +
				session("3", nil) + prompt + show +
				"false\n" + prompt + "echo rc=$?\n" +
				"true one two\n" + `echo "last=$_"` + "\n" +
				`eval "$(` + wrapper + ` --hook)"` + "\n" + `echo "hooks=$(printf %s "${PROMPT_COMMAND-}${precmd_functions-}" | tr ' ' '\n' | grep -c _box_env | tr -d ' ')"` + "\n"

			got := run(t, home, shell, "-c", script)
			want := "unset|unset|kept\n" +
				"it's one|two\nlines|kept\n" +
				"again|unset|kept\n" +
				"unset|unset|kept\n" +
				"unset|unset|kept\n" +
				"rc=1\nlast=two\nhooks=1\n"

			if got != want {
				t.Errorf("the shell saw\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// A shell that starts while a session is open has them from its first line.
func TestTheHookLoadsAtOnce(t *testing.T) {
	home, wrapper := machine(t, []env.Var{{Name: "A", Value: "1"}})

	if got := run(t, home, "bash", "-c", `eval "$(`+wrapper+` --hook)"; echo "$A"`); got != "1\n" {
		t.Errorf("the shell saw %q", got)
	}
}
