// Copyright 2026 Simone Vellei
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

package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	ticket "github.com/henomis/shortribs"
)

var binary string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "shortribs")
	if err != nil {
		panic(err)
	}

	binary = filepath.Join(dir, "shortribs")
	out, err := exec.Command("go", "build", "-o", binary, ".").CombinedOutput()

	code := 1
	if err == nil {
		code = m.Run()
	} else {
		fmt.Fprintf(os.Stderr, "build: %v: %s", err, out)
	}

	os.RemoveAll(dir)
	os.Exit(code)
}

// cli runs the binary in one directory.
type cli struct {
	t   *testing.T
	dir string
}

// newRepo returns a cli in a new git repo.
func newRepo(t *testing.T) cli {
	for _, v := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(v, "") // restored after the test
		os.Unsetenv(v)
	}

	c := cli{t, t.TempDir()}
	c.git("init", "-q")

	return c
}

func (c cli) git(args ...string) string {
	c.t.Helper()

	cmd := exec.Command("git", args...)
	cmd.Dir = c.dir

	out, err := cmd.CombinedOutput()
	if err != nil {
		c.t.Fatalf("git %v: %v: %s", args, err, out)
	}

	return string(out)
}

func (c cli) exec(stdin string, args ...string) (stdout, stderr string, code int) {
	c.t.Helper()

	cmd := exec.Command(binary, args...)
	cmd.Dir = c.dir
	cmd.Stdin = strings.NewReader(stdin)

	var o, e bytes.Buffer

	cmd.Stdout, cmd.Stderr = &o, &e
	if err := cmd.Run(); cmd.ProcessState == nil {
		c.t.Fatal(err)
	}

	return o.String(), e.String(), cmd.ProcessState.ExitCode()
}

// ok runs a command that must succeed and returns its stdout.
func (c cli) ok(stdin string, args ...string) string {
	c.t.Helper()

	stdout, stderr, code := c.exec(stdin, args...)
	if code != 0 || stderr != "" {
		c.t.Fatalf("%q: exit code %d, stderr %q", args, code, stderr)
	}

	return stdout
}

// want runs a command that must succeed and print exactly stdout.
func (c cli) want(stdout string, args ...string) {
	c.t.Helper()

	if got := c.ok("", args...); got != stdout {
		c.t.Errorf("%q\ngot  %q\nwant %q", args, got, stdout)
	}
}

// fail runs a command that must fail and mention text on stderr only.
func (c cli) fail(text string, args ...string) {
	c.t.Helper()

	stdout, stderr, code := c.exec("", args...)
	if code != 1 || stdout != "" || !strings.Contains(stderr, text) {
		c.t.Errorf("%q: exit code %d, stdout %q, stderr %q, want %q", args, code, stdout, stderr, text)
	}
}

// mcp connects a real MCP client to `shortribs mcp`.
func (c cli) mcp(args ...string) *mcp.ClientSession {
	c.t.Helper()

	cmd := exec.Command(binary, append([]string{"mcp"}, args...)...)
	cmd.Dir = c.dir

	s, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(c.t.Context(), &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		c.t.Fatal(err)
	}

	c.t.Cleanup(func() {
		if closeErr := s.Close(); closeErr != nil {
			c.t.Errorf("shortribs mcp: %v", closeErr)
		}
	})

	return s
}

func call(t *testing.T, s *mcp.ClientSession, tool string, in map[string]any) string {
	t.Helper()

	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: in})
	if err != nil {
		t.Fatal(err)
	}

	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		t.Fatalf("%s: %s", tool, text)
	}

	return text
}

// SPEC §6.12
func TestCommandsMatchTools(t *testing.T) {
	// Each maps a tool to its fields, with whether they are required.
	tools, cmds := map[string]map[string]bool{}, map[string]map[string]bool{}

	c := newRepo(t)

	res, err := c.mcp().ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	for _, tool := range res.Tools {
		data, jsonErr := json.Marshal(tool.InputSchema)
		if jsonErr != nil {
			t.Fatal(jsonErr)
		}

		var schema struct {
			Properties map[string]any
			Required   []string
		}
		if jsonErr = json.Unmarshal(data, &schema); jsonErr != nil {
			t.Fatal(jsonErr)
		}

		tools[tool.Name] = map[string]bool{}
		for name := range schema.Properties {
			tools[tool.Name][name] = slices.Contains(schema.Required, name)
		}
	}

	for _, cmd := range commands {
		if cmd.tool == "mcp" || cmd.tool == "web" {
			continue // they serve the operations, they are not operations
		}

		flags, positional, required := cmd.fields()
		fields := map[string]bool{}
		add := func(f *flag.Flag) {
			fields[strings.ReplaceAll(f.Name, "-", "_")] = slices.Contains(required, f.Name)
		}
		flags.VisitAll(add)
		positional.VisitAll(add)

		cmds[cmd.tool] = fields
	}

	if len(tools) == 0 || !reflect.DeepEqual(tools, cmds) {
		t.Errorf("MCP tools   %v\nCLI commands %v", tools, cmds)
	}

	// The binary really offers them.
	for tool, fields := range tools {
		help := c.ok("", append(strings.Split(tool, "_"), "--help")...)

		for name := range fields {
			flagName := "  -" + strings.ReplaceAll(name, "_", "-")
			if name == "id" || name == "name" {
				flagName = "<" + name + ">"
			}

			if !strings.Contains(help, flagName) {
				t.Errorf("%s --help has no %q:\n%s", tool, flagName, help)
			}
		}
	}
}

func TestHelp(t *testing.T) {
	c := cli{t, t.TempDir()} // needs no repo

	help := c.ok("", "--help")
	for _, cmd := range commands {
		if !strings.Contains(help, "  "+cmd.name()+" ") {
			t.Errorf("--help has no %q", cmd.name())
		}
	}
	// SPEC §4.19
	if help = c.ok("", "board", "delete", "-h"); !strings.Contains(help, "MUST ask a human, and get a yes for this specific board") {
		t.Errorf("board delete does not require a human's yes: %s", help)
	}

	if help = c.ok("", "mcp", "--help"); !strings.Contains(help, "-db") || strings.Contains(help, "-json") {
		t.Errorf("mcp --help: %s", help)
	}

	help = c.ok("", "web", "--help")
	if !strings.Contains(help, "-db") || !strings.Contains(help, "-port") || !strings.Contains(help, "default 4680") || strings.Contains(help, "-json") {
		t.Errorf("web --help: %s", help)
	}
}

func TestVersion(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "shortribs")
	// As .goreleaser.yaml builds a release.
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.released=v1.2.3", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}

	out, err := exec.Command(bin, "--version").Output()
	if err != nil || string(out) != "shortribs v1.2.3\n" {
		t.Errorf("got %q, %v", out, err)
	}
}

// The examples of SPEC §5, and the text output of every command.
func TestText(t *testing.T) {
	c := newRepo(t)
	c.want("no boards\n", "board", "list")
	c.want("login-page: 0 ready, 0 blocked, 0 claimed, 0 closed\n", "board", "create", "login-page")
	c.want("no tickets\n", "ticket", "list", "--board", "login-page")
	c.want("1 [ready] First\n", "ticket", "create", "--board", "login-page", "--title", "First")
	c.want("2 [ready] Second\n", "ticket", "create", "--board=login-page", "--title=Second")

	if got := c.ok("Use *HTML*.\n\n- [ ] works\n", "ticket", "create", "--board", "login-page", "--title", "Add form", "--blocked-by", "1,2", "--body", "-"); got != "3 [blocked] Add form (blockers: 1 2)\n" {
		t.Errorf("ticket create: %q", got)
	}

	c.want("counts: 1 ready, 1 blocked, 1 claimed, 0 closed\n1 [claimed by impl-1] First\nboard: login-page\n",
		"ticket", "claim", "--board", "login-page", "--agent", "impl-1")
	c.want("1 [closed] First\nnow ready:\nno tickets\n",
		"ticket", "close", "1", "--agent", "impl-1", "--resolution", "done in abc123")
	c.want("counts: 0 ready, 1 blocked, 1 claimed, 1 closed\n2 [claimed by impl-1] Second\nboard: login-page\n",
		"ticket", "claim", "--agent", "impl-1", "2")
	// SPEC §4.4
	c.want("no ticket is ready\ncounts: 0 ready, 1 blocked, 1 claimed, 1 closed\n",
		"ticket", "claim", "--board", "login-page", "--agent", "impl-2")
	c.want("2 [ready] Second\n", "ticket", "release", "2")
	c.want("2 [closed] Second\nnow ready:\n3 [ready] Add form (blockers: 1 2)\n",
		"ticket", "close", "--agent", "x", "2", "--resolution", "not needed")
	c.want("3 [ready] Add form (blockers: 1 2)\nboard: login-page\nblocker 1 [closed] First: done in abc123\nblocker 2 [closed] Second: not needed\n\nUse *HTML*.\n\n- [ ] works\n",
		"ticket", "get", "3")
	c.want("1 [closed] First\nboard: login-page\nresolution: done in abc123\n", "ticket", "get", "1")
	c.want("1 [closed] First\n2 [closed] Second\n", "ticket", "list", "--board", "login-page", "--state", "closed")
	c.want("login-page: 1 ready, 0 blocked, 0 claimed, 2 closed\n", "board", "list")

	c.ok("", "ticket", "claim", "3", "--agent", "a")
	c.fail(`ticket 3 by "a"`, "board", "delete", "login-page")
	c.want("deleted login-page\n", "board", "delete", "--force", "login-page")
	c.want("no boards\n", "board", "list")

	// A newline in a value cannot fake another ticket.
	c.ok("", "board", "create", "b")
	c.want("4 [ready] real 99 [ready] fake\n", "ticket", "create", "--board", "b", "--title", "real\n99 [ready] fake")
	c.ok("", "ticket", "create", "--board", "b", "--title", "next", "--blocked-by", "4")
	c.ok("", "ticket", "close", "4", "--agent", "a", "--resolution", "done\nblocker 9")
	c.want("5 [ready] next (blockers: 4)\nboard: b\nblocker 4 [closed] real 99 [ready] fake: done blocker 9\n", "ticket", "get", "5")
}

func TestUpdate(t *testing.T) {
	c := newRepo(t)
	c.ok("", "board", "create", "b")

	for range 3 {
		c.ok("", "ticket", "create", "--board", "b", "--title", "t", "--body", "old")
	}

	check := func(stdin, title, body string, blockedBy []int64, args ...string) {
		t.Helper()

		c.ok(stdin, append([]string{"ticket", "update"}, args...)...)

		var got ticket.FullTicket
		if err := json.Unmarshal([]byte(c.ok("", "ticket", "get", "--json", "3")), &got); err != nil {
			t.Fatal(err)
		}

		if got.Title != title || got.Body != body || !slices.Equal(got.BlockedBy, blockedBy) {
			t.Errorf("%q: got %+v", args, got)
		}
	}
	check("", "new", "old", nil, "3", "--title", "new")
	check("from stdin\n", "new", "from stdin\n", nil, "3", "--body", "-")
	check("", "new", "from stdin\n", []int64{1, 2}, "3", "--add-blockers", "1, 2")
	check("", "new", "", []int64{2}, "--body", "", "3", "--remove-blockers", "1")
	c.fail("title is required", "ticket", "update", "3", "--title", "")
}

// Operations through the CLI and through MCP mix on one database, and --json
// prints what MCP returns.
func TestJSONMatchesMCP(t *testing.T) {
	c := newRepo(t)
	db := filepath.Join(t.TempDir(), "other.db")
	s := c.mcp("--db", db)
	same := func(tool string, in map[string]any, args ...string) string {
		t.Helper()

		got := c.ok("", append(append(strings.Split(tool, "_"), "--json", "--db", db), args...)...)
		want := call(t, s, tool, in)

		var g, w any // the order of the fields differs
		if err := errors.Join(json.Unmarshal([]byte(got), &g), json.Unmarshal([]byte(want), &w)); err != nil {
			t.Fatal(err)
		}

		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s\nCLI %s\nMCP %s", tool, got, want)
		}

		return got
	}

	c.ok("", "board", "create", "b", "--db", db)
	call(t, s, "ticket_create", map[string]any{"board": "b", "title": "<one> & two", "body": "x"})
	c.ok("", "ticket", "create", "--db", db, "--board", "b", "--title", "two", "--blocked-by", "1")
	c.ok("", "ticket", "claim", "1", "--db", db, "--agent", "a")

	same("board_list", nil)
	same("ticket_list", map[string]any{"board": "b", "state": "blocked"}, "--board", "b", "--state", "blocked")
	same("ticket_get", map[string]any{"id": 2}, "2")

	if got := same("ticket_claim", map[string]any{"board": "b", "agent": "z"}, "--board", "b", "--agent", "z"); !strings.HasPrefix(got, `{"ticket":null,`) {
		t.Errorf("ticket claim with nothing ready: %s", got)
	}

	var closed ticket.CloseOutput
	if err := json.Unmarshal([]byte(c.ok("", "ticket", "close", "1", "--db", db, "--json", "--agent", "a", "--resolution", "r")), &closed); err != nil {
		t.Fatal(err)
	}

	if closed.Ticket.Resolution != "r" || len(closed.NowReady) != 1 || closed.NowReady[0].ID != 2 {
		t.Errorf("ticket close: %+v", closed)
	}

	if _, err := os.Stat(filepath.Join(c.dir, ".git", "shortribs.db")); !os.IsNotExist(err) {
		t.Errorf("--db was ignored: %v", err)
	}
}

func TestWeb(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			c := newRepo(t)
			c.ok("", "board", "create", "b")

			cmd := exec.CommandContext(t.Context(), binary, "web", "--port", "0")
			cmd.Dir = c.dir

			var stderr bytes.Buffer

			cmd.Stderr = &stderr

			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}

			if err = cmd.Start(); err != nil {
				t.Fatal(err)
			}

			out := bufio.NewReader(stdout)
			line, _ := out.ReadString('\n')

			url, ok := strings.CutSuffix(line, "  (Ctrl-C to stop)\n")
			if !ok || !strings.HasPrefix(url, "http://127.0.0.1:") {
				t.Fatalf("got %q", line)
			}

			page := func() string {
				t.Helper()

				res, getErr := http.Get(url + "/boards/b")
				if getErr != nil {
					t.Fatal(getErr)
				}
				defer res.Body.Close()

				body, readErr := io.ReadAll(res.Body)
				if readErr != nil || res.StatusCode != http.StatusOK {
					t.Fatalf("%s: %s, %v", url, res.Status, readErr)
				}

				return string(body)
			}

			if strings.Contains(page(), "Add form") {
				t.Error("the ticket is there before its creation")
			}

			c.ok("", "ticket", "create", "--board", "b", "--title", "Add form")

			if got := page(); !strings.Contains(got, "Add form") {
				t.Errorf("no new ticket in %s", got)
			}

			port := url[strings.LastIndex(url, ":")+1:]
			c.fail("--port", "web", "--port", port) // taken

			if err = cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}

			rest, _ := io.ReadAll(out)
			if err = cmd.Wait(); err != nil || len(rest) > 0 || stderr.Len() > 0 {
				t.Errorf("after the signal: %v, stdout %q, stderr %q", err, rest, &stderr)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	c := newRepo(t)
	c.ok("", "board", "create", "b")
	c.fail("unknown command")
	c.fail(`unknown command "ticket open 1"`, "ticket", "open", "1")
	c.fail("ticket 7 not found", "ticket", "get", "7")
	c.fail("ticket 10 not found", "ticket", "get", "010")
	c.fail("not defined: -nope", "ticket", "get", "7", "--nope")
	c.fail(`unexpected argument "8"`, "ticket", "get", "7", "8")
	c.fail(`unexpected argument "x"`, "board", "list", "x")
	c.fail(`invalid id "x"`, "ticket", "get", "x")
	c.fail("id is required", "ticket", "get")
	c.fail("name is required", "board", "delete", "--force")
	c.fail("--title is required", "ticket", "create", "--board", "b")
	c.fail("--resolution is required", "ticket", "close", "1", "--agent", "a")
	c.fail("either id or board is required", "ticket", "claim", "--agent", "a")
	c.fail("either id or board is required", "ticket", "claim", "0", "--board", "b", "--agent", "a")
	c.fail("ticket 0 not found", "ticket", "claim", "0", "--agent", "a")
	c.fail("blocked-by", "ticket", "create", "--board", "b", "--title", "t", "--blocked-by", "1,x")
	c.fail("--host must be an IP address", "web", "--host", "")
	c.fail("--host must be an IP address", "web", "--host", "example.com")
	c.fail("--host", "web", "--host", "192.0.2.1", "--port", "0") // not an address of this machine
	c.fail("--port", "web", "--port", "70000")
	c.fail("--port", "web", "--port", "-1")
	c.fail("invalid value \"x\" for flag -port", "web", "--port", "x")
	c.fail("database path is required", "board", "list", "--db", "")

	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(c.dir))
	outside := cli{t, t.TempDir()}
	outside.fail("--db", "board", "list")
	outside.fail("--db", "mcp")
	outside.want("no boards\n", "board", "list", "--db", "x.db")
}

// SPEC §6.11
func TestWorktrees(t *testing.T) {
	a := newRepo(t)
	a.git("-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x")

	b := cli{t, filepath.Join(t.TempDir(), "worktree")}
	a.git("worktree", "add", "-q", b.dir)

	a.ok("", "board", "create", "b")
	a.ok("", "ticket", "create", "--board", "b", "--title", "from a")
	b.ok("", "ticket", "create", "--board", "b", "--title", "from b")
	b.ok("", "ticket", "claim", "1", "--agent", "impl")

	want := "1 [claimed by impl] from a\n2 [ready] from b\n"
	a.want(want, "ticket", "list", "--board", "b")
	b.want(want, "ticket", "list", "--board", "b")

	if got := call(t, b.mcp(), "board_list", nil); !strings.Contains(got, `"claimed":1`) {
		t.Errorf("shortribs mcp in a worktree: %s", got)
	}

	for _, c := range []cli{a, b} {
		if got := c.git("status", "--porcelain", "--ignored"); got != "" {
			t.Errorf("git status in %s: %s", c.dir, got)
		}
	}
}
