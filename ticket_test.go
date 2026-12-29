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

package ticket

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// TestMain lets tests re-execute this binary as a separate agent process.
func TestMain(m *testing.M) {
	name := os.Getenv("SHORTRIBS_TEST_CHILD")
	if name == "" {
		os.Exit(m.Run())
	}

	if err := runChild(name, os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func openTest(t *testing.T, path string, boards ...string) *Store {
	t.Helper()

	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { s.Close() })

	for _, b := range boards {
		if _, err = s.BoardCreate(t.Context(), BoardCreateInput{b}); err != nil {
			t.Fatal(err)
		}
	}

	return s
}

func newStore(t *testing.T, boards ...string) *Store {
	t.Helper()
	// The odd name checks that the path is escaped in the SQLite URI.
	return openTest(t, filepath.Join(t.TempDir(), "a ?#%41.db"), boards...)
}

func create(t *testing.T, s *Store, board string, blockedBy ...int64) int64 {
	t.Helper()

	tk, err := s.TicketCreate(t.Context(), CreateInput{Board: board, Title: "t", Body: "b", BlockedBy: blockedBy})
	if err != nil {
		t.Fatal(err)
	}

	return tk.ID
}

func get(t *testing.T, s *Store, id int64) FullTicket {
	t.Helper()

	tk, err := s.TicketGet(t.Context(), GetInput{id})
	if err != nil {
		t.Fatal(err)
	}

	return tk
}

func claim(t *testing.T, s *Store, id int64, agent string) {
	t.Helper()

	if _, err := s.TicketClaim(t.Context(), ClaimInput{ID: &id, Agent: agent}); err != nil {
		t.Fatal(err)
	}
}

func closeTicket(t *testing.T, s *Store, id int64, agent string) CloseOutput {
	t.Helper()

	out, err := s.TicketClose(t.Context(), CloseInput{id, agent, "done"})
	if err != nil {
		t.Fatal(err)
	}

	return out
}

func wantErr(t *testing.T, err error, text string) {
	t.Helper()

	if err == nil || !strings.Contains(err.Error(), text) {
		t.Fatalf("got error %v, want one containing %q", err, text)
	}
}

func TestBoardCreate(t *testing.T) {
	s := newStore(t, "login-page", "0.a_b")
	for _, name := range []string{"", "-a", ".a", "_a", "Login", "a b", "a/b", "é", "a\n"} {
		_, err := s.BoardCreate(t.Context(), BoardCreateInput{name})
		wantErr(t, err, "invalid board name")
	}

	_, err := s.BoardCreate(t.Context(), BoardCreateInput{"login-page"})
	wantErr(t, err, "already exists")
}

func TestStates(t *testing.T) {
	s := newStore(t, "a", "empty")
	closed, claimed := create(t, s, "a"), create(t, s, "a")
	ready, blocked := create(t, s, "a", closed), create(t, s, "a", closed, claimed)
	closeTicket(t, s, closed, "impl-1")
	claim(t, s, claimed, "impl-1")

	for state, id := range map[State]int64{Closed: closed, Claimed: claimed, Ready: ready, Blocked: blocked} {
		out, err := s.TicketList(t.Context(), ListInput{"a", state})
		if err != nil || len(out.Tickets) != 1 || out.Tickets[0].ID != id || out.Tickets[0].State != state {
			t.Errorf("list %s: %+v, %v; want ticket %d", state, out, err, id)
		}
	}

	all, err := s.TicketList(t.Context(), ListInput{Board: "a"})
	if err != nil || len(all.Tickets) != 4 {
		t.Errorf("list all: %+v, %v", all, err)
	}

	_, err = s.TicketList(t.Context(), ListInput{"a", "open"})
	wantErr(t, err, "invalid state")
	_, err = s.TicketList(t.Context(), ListInput{Board: "nope"})
	wantErr(t, err, "not found")

	boards, err := s.BoardList(t.Context(), BoardListInput{})

	want := []Board{{"a", Counts{1, 1, 1, 1}}, {"empty", Counts{}}}
	if err != nil || !reflect.DeepEqual(boards.Boards, want) {
		t.Errorf("boards: %+v, %v; want %+v", boards.Boards, err, want)
	}

	got := get(t, s, blocked)

	wantBlockers := []Blocker{{closed, "t", Closed, "done"}, {claimed, "t", Claimed, ""}}
	if got.Body != "b" || !reflect.DeepEqual(got.Blockers, wantBlockers) {
		t.Errorf("get: %+v; want blockers %+v", got, wantBlockers)
	}

	if c := get(t, s, closed); c.ClosedAt == nil || !c.ClosedAt.After(c.CreatedAt) || c.CreatedAt.IsZero() {
		t.Errorf("timestamps: %+v", c)
	}

	title := "x"
	_, err = s.TicketUpdate(t.Context(), UpdateInput{ID: closed, Title: &title})
	wantErr(t, err, "closed")
}

func TestCreateAndUpdate(t *testing.T) {
	s := newStore(t, "a", "b")
	_, err := s.TicketCreate(t.Context(), CreateInput{Board: "a", Title: " "})
	wantErr(t, err, "title is required")
	_, err = s.TicketCreate(t.Context(), CreateInput{Board: "nope", Title: "t"})
	wantErr(t, err, "not found")

	one, two, other := create(t, s, "a"), create(t, s, "a"), create(t, s, "b")
	_, err = s.TicketCreate(t.Context(), CreateInput{Board: "a", Title: "t", BlockedBy: []int64{one, other}})
	wantErr(t, err, "on board")
	_, err = s.TicketCreate(t.Context(), CreateInput{Board: "a", Title: "t", BlockedBy: []int64{99}})
	wantErr(t, err, "ticket 99 not found")

	if all, _ := s.TicketList(t.Context(), ListInput{Board: "a"}); len(all.Tickets) != 2 {
		t.Errorf("a refused create left a ticket behind: %+v", all)
	}

	title, empty := "new", ""
	before := get(t, s, two)

	got, err := s.TicketUpdate(t.Context(), UpdateInput{ID: two, Title: &title, AddBlockers: []int64{one, one}})
	if err != nil || got.Title != "new" || get(t, s, two).Body != "b" || !reflect.DeepEqual(got.BlockedBy, []int64{one}) ||
		!got.UpdatedAt.After(before.UpdatedAt) || !got.CreatedAt.Equal(before.CreatedAt) {
		t.Errorf("update: %+v, %v", got, err)
	}

	got, err = s.TicketUpdate(t.Context(), UpdateInput{ID: two, Body: &empty, RemoveBlockers: []int64{one}})
	if err != nil || got.Title != "new" || get(t, s, two).Body != "" || got.BlockedBy == nil || len(got.BlockedBy) != 0 {
		t.Errorf("update: %+v, %v", got, err)
	}

	_, err = s.TicketUpdate(t.Context(), UpdateInput{ID: two, Title: &empty})
	wantErr(t, err, "title is required")
	_, err = s.TicketUpdate(t.Context(), UpdateInput{ID: two, AddBlockers: []int64{other}})
	wantErr(t, err, "on board")
	_, err = s.TicketUpdate(t.Context(), UpdateInput{ID: 99})
	wantErr(t, err, "not found")
}

// SPEC §6.4
func TestCyclesRefused(t *testing.T) {
	s := newStore(t, "a")
	one := create(t, s, "a")
	two := create(t, s, "a", one)
	three := create(t, s, "a", two)
	free := create(t, s, "a")
	graph := func() (g [][]int64) {
		for _, id := range []int64{one, two, three, free} {
			g = append(g, get(t, s, id).BlockedBy)
		}

		return g
	}
	before := graph()

	for _, blocker := range []int64{one, two, three} {
		// The valid Blocker "free" must be rolled back with the refused one.
		_, err := s.TicketUpdate(t.Context(), UpdateInput{ID: one, AddBlockers: []int64{free, blocker}})
		wantErr(t, err, "cycle")
	}

	_, err := s.TicketCreate(t.Context(), CreateInput{Board: "a", Title: "t", BlockedBy: []int64{free + 1}})
	wantErr(t, err, "cycle")

	if after := graph(); !reflect.DeepEqual(before, after) {
		t.Errorf("graph changed from %v to %v", before, after)
	}
}

// SPEC §6.10
func TestIDsNotReused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s := openTest(t, path, "a")
	create(t, s, "a")

	last := create(t, s, "a")
	if _, err := s.BoardDelete(t.Context(), BoardDeleteInput{Name: "a"}); err != nil {
		t.Fatal(err)
	}

	s = openTest(t, path, "a")
	if id := create(t, s, "a"); id <= last {
		t.Errorf("id %d reused, last was %d", id, last)
	}
}

// children are the bodies of the separate agent processes. What they print is
// returned by runChildren.
var children = map[string]func(s *Store, arg string) error{
	"add-blockers": func(s *Store, arg string) error {
		var in UpdateInput
		if err := json.Unmarshal([]byte(arg), &in); err != nil {
			return err
		}

		for _, b := range in.AddBlockers {
			if _, err := s.TicketUpdate(context.Background(), UpdateInput{ID: in.ID, AddBlockers: []int64{b}}); err != nil {
				return err
			}
		}

		return nil
	},
	"claim-first": func(s *Store, agent string) error {
		_, err := s.TicketClaim(context.Background(), ClaimInput{ID: new(int64(1)), Agent: agent})
		if err == nil {
			fmt.Println(agent)
		} else if !strings.Contains(err.Error(), "is claimed by") {
			return err
		}

		return nil
	},
	"drain": func(s *Store, agent string) error {
		for {
			out, err := s.TicketClaim(context.Background(), ClaimInput{Board: "a", Agent: agent})
			if err != nil || out.Ticket == nil {
				return err
			}

			fmt.Println(out.Ticket.ID)

			if _, err = s.TicketClose(context.Background(), CloseInput{out.Ticket.ID, agent, "done"}); err != nil {
				return err
			}
		}
	},
}

func runChild(name, path, arg string) error {
	s, err := Open(path)
	if err != nil {
		return err
	}
	defer s.Close()

	io.Copy(io.Discard, os.Stdin) // wait until the parent has started every process

	return children[name](s, arg)
}

// runChildren runs one process per arg, all at once, and returns the words they printed.
func runChildren(t *testing.T, name, path string, args ...string) []string {
	t.Helper()

	start, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	defer release.Close()

	cmds := make([]*exec.Cmd, 0, len(args))

	for _, arg := range args {
		cmd := exec.CommandContext(t.Context(), os.Args[0], path, arg)

		cmd.Env = append(os.Environ(), "SHORTRIBS_TEST_CHILD="+name)

		cmd.Stdin, cmd.Stdout, cmd.Stderr = start, new(bytes.Buffer), new(bytes.Buffer)
		if err = cmd.Start(); err != nil {
			t.Fatal(err)
		}

		cmds = append(cmds, cmd)
	}

	release.Close()

	words := make([]string, 0, len(cmds))

	for _, cmd := range cmds {
		if err = cmd.Wait(); err != nil {
			t.Errorf("child: %v: %s", err, cmd.Stderr)
		}

		words = append(words, strings.Fields(cmd.Stdout.(*bytes.Buffer).String())...)
	}

	return words
}

var agents = []string{"impl-1", "impl-2", "impl-3", "impl-4", "impl-5", "impl-6", "impl-7", "impl-8"}

// SPEC §6.1
func TestOneClaimWinsAcrossProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s := openTest(t, path, "a")
	id := create(t, s, "a")

	winners := runChildren(t, "claim-first", path, agents...)
	if holder := get(t, s, id).ClaimedBy; len(winners) != 1 || winners[0] != holder {
		t.Errorf("winners %v, holder %q", winners, holder)
	}
}

// SPEC §6.2
func TestConcurrentBlockersFromProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s := openTest(t, path, "a")
	target := create(t, s, "a")

	const processes, each = 8, 10

	want := make([]int64, 0, processes*each)
	args := make([]string, 0, processes)

	for range processes {
		in := UpdateInput{ID: target}
		for range each {
			in.AddBlockers = append(in.AddBlockers, create(t, s, "a"))
		}

		want = append(want, in.AddBlockers...)

		arg, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}

		args = append(args, string(arg))
	}

	runChildren(t, "add-blockers", path, args...)

	if got := get(t, s, target).BlockedBy; !reflect.DeepEqual(got, want) {
		t.Errorf("got blockers %v, want %v", got, want)
	}
}

// SPEC §6.3
func TestDrainAcrossProcesses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s := openTest(t, path, "a")

	want := make([]string, 0, 60)

	for i := range cap(want) {
		var blockedBy []int64
		if i%3 == 2 { // some Tickets only become ready while the processes run
			blockedBy = []int64{int64(i)}
		}

		want = append(want, fmt.Sprint(create(t, s, "a", blockedBy...)))
	}

	got := runChildren(t, "drain", path, agents...)
	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Errorf("handed out %v, want %v", got, want)
	}

	out, err := s.TicketClaim(t.Context(), ClaimInput{Board: "a", Agent: "x"})
	if err != nil || out.Ticket != nil || out.Counts != (Counts{Closed: 60}) {
		t.Errorf("claim on a finished board: %+v, %v", out, err)
	}
}

// SPEC §4.1-6, §6.8
func TestClaim(t *testing.T) {
	s := newStore(t, "a", "b")
	for in, text := range map[ClaimInput]string{
		{Board: "a", Agent: " "}: "agent is required",
		{Agent: "x"}:             "either id or board",
		{ID: new(int64(1)), Board: "a", Agent: "x"}: "either id or board",
		{ID: new(int64(99)), Agent: "x"}:            "ticket 99 not found",
		{ID: new(int64(0)), Agent: "x"}:             "ticket 0 not found",
		{ID: new(int64(0)), Board: "a", Agent: "x"}: "either id or board",
		{Board: "nope", Agent: "x"}:                 "not found",
	} {
		_, err := s.TicketClaim(t.Context(), in)
		wantErr(t, err, text)
	}

	// The oldest Ticket is blocked, so the next one is handed out first.
	oldest, two, three := create(t, s, "a"), create(t, s, "a"), create(t, s, "a")

	other := create(t, s, "b")
	if _, err := s.TicketUpdate(t.Context(), UpdateInput{ID: oldest, AddBlockers: []int64{two}}); err != nil {
		t.Fatal(err)
	}

	out, err := s.TicketClaim(t.Context(), ClaimInput{Board: "a", Agent: "x"})
	if err != nil || out.Ticket == nil || out.Ticket.ID != two || out.Ticket.State != Claimed ||
		out.Ticket.ClaimedBy != "x" || out.Ticket.Body != "b" || out.Counts != (Counts{Ready: 1, Blocked: 1, Claimed: 1}) {
		t.Fatalf("claim: %+v, %v", out, err)
	}

	for _, in := range []ClaimInput{{Board: "a", Agent: "x"}, {ID: &three, Agent: "x"}, {ID: &two, Agent: "x"}} {
		_, err = s.TicketClaim(t.Context(), in)
		wantErr(t, err, fmt.Sprintf("already holds ticket %d", two))
	}

	out, err = s.TicketClaim(t.Context(), ClaimInput{Board: "b", Agent: "x"})
	if err != nil || out.Ticket == nil || out.Ticket.ID != other || out.Counts != (Counts{Claimed: 1}) {
		t.Fatalf("claim on another board: %+v, %v", out, err)
	}

	_, err = s.TicketClaim(t.Context(), ClaimInput{ID: &two, Agent: "y"})
	wantErr(t, err, `claimed by "x"`)
	_, err = s.TicketClaim(t.Context(), ClaimInput{ID: &oldest, Agent: "y"})
	wantErr(t, err, fmt.Sprintf("blocked by open tickets [%d]", two))
	claim(t, s, three, "y")

	out, err = s.TicketClaim(t.Context(), ClaimInput{Board: "a", Agent: "z"})
	if err != nil || out.Ticket != nil || out.Counts != (Counts{Blocked: 1, Claimed: 2}) {
		t.Errorf("claim with nothing ready: %+v, %v", out, err)
	}

	closeTicket(t, s, three, "y")
	_, err = s.TicketClaim(t.Context(), ClaimInput{ID: &three, Agent: "y"})
	wantErr(t, err, "already closed")
}

// SPEC §4.7
func TestRelease(t *testing.T) {
	s := newStore(t, "a")
	id := create(t, s, "a")
	_, err := s.TicketRelease(t.Context(), ReleaseInput{id})
	wantErr(t, err, "not claimed")
	_, err = s.TicketRelease(t.Context(), ReleaseInput{99})
	wantErr(t, err, "not found")
	claim(t, s, id, "x")

	got, err := s.TicketRelease(t.Context(), ReleaseInput{id})
	if err != nil || got.State != Ready || got.ClaimedBy != "" {
		t.Errorf("release: %+v, %v", got, err)
	}

	claim(t, s, id, "y")
}

// SPEC §4.9, §6.5
func TestOpenBlockerReleasesClaim(t *testing.T) {
	s := newStore(t, "a")
	id, closed, open := create(t, s, "a"), create(t, s, "a"), create(t, s, "a")
	closeTicket(t, s, closed, "x")
	claim(t, s, id, "x")

	got, err := s.TicketUpdate(t.Context(), UpdateInput{ID: id, AddBlockers: []int64{closed}})
	if err != nil || got.State != Claimed || got.ClaimedBy != "x" {
		t.Errorf("a closed blocker must not release the claim: %+v, %v", got, err)
	}

	got, err = s.TicketUpdate(t.Context(), UpdateInput{ID: id, AddBlockers: []int64{open}})
	if err != nil || got.State != Blocked || got.ClaimedBy != "" {
		t.Errorf("an open blocker must release the claim: %+v, %v", got, err)
	}

	closeTicket(t, s, open, "x")

	if got := get(t, s, id); got.State != Ready {
		t.Errorf("after closing the blocker: %+v", got)
	}
}

// SPEC §4.11-17, §6.6, §6.7
func TestClose(t *testing.T) {
	s := newStore(t, "a")
	one, two := create(t, s, "a"), create(t, s, "a")
	dependent, both := create(t, s, "a", one), create(t, s, "a", one, two)
	create(t, s, "a") // ready all along, so never reported
	claim(t, s, one, "x")

	for in, text := range map[CloseInput]string{
		{one, "x", " "}:     "resolution is required",
		{one, "", "done"}:   "agent is required",
		{one, "y", "done"}:  `claimed by "x"`,
		{both, "x", "done"}: fmt.Sprintf("blocked by open tickets [%d %d]", one, two),
		{99, "x", "done"}:   "not found",
	} {
		_, err := s.TicketClose(t.Context(), in)
		wantErr(t, err, text)
	}

	if got := get(t, s, one); got.State != Claimed {
		t.Errorf("a refused close changed the ticket: %+v", got)
	}

	readyIDs := func(out CloseOutput) (ids []int64) {
		for _, tk := range out.NowReady {
			ids = append(ids, tk.ID)
		}

		return ids
	}

	out := closeTicket(t, s, one, "x")
	if out.Ticket.State != Closed || out.Ticket.Resolution != "done" || out.Ticket.ClosedAt == nil || out.Ticket.ClaimedBy != "" ||
		!slices.Equal(readyIDs(out), []int64{dependent}) {
		t.Errorf("close: %+v", out)
	}

	if out = closeTicket(t, s, two, "y"); !slices.Equal(readyIDs(out), []int64{both}) { // ready, without a Claim
		t.Errorf("close: %+v", out)
	}

	if out = closeTicket(t, s, both, "y"); out.NowReady == nil || len(out.NowReady) != 0 {
		t.Errorf("close: %+v", out)
	}

	_, err := s.TicketClose(t.Context(), CloseInput{one, "x", "again"})
	wantErr(t, err, "already closed")
	claim(t, s, dependent, "x") // closing ended x's Claim
}

// SPEC §4.20, §4.21, §6.9
func TestBoardDelete(t *testing.T) {
	s := newStore(t, "a", "b")
	one, two, other := create(t, s, "a"), create(t, s, "a"), create(t, s, "b")
	create(t, s, "a", one)
	claim(t, s, one, "x")
	claim(t, s, two, "y")
	_, err := s.BoardDelete(t.Context(), BoardDeleteInput{Name: "nope"})
	wantErr(t, err, "not found")
	_, err = s.BoardDelete(t.Context(), BoardDeleteInput{Name: "a"})
	wantErr(t, err, fmt.Sprintf(`ticket %d by "x", ticket %d by "y"`, one, two))
	get(t, s, one)

	out, err := s.BoardDelete(t.Context(), BoardDeleteInput{"a", true})
	if err != nil || out.Name != "a" {
		t.Fatalf("delete: %+v, %v", out, err)
	}

	_, err = s.TicketGet(t.Context(), GetInput{one})
	wantErr(t, err, "not found")
	closeTicket(t, s, other, "x")

	if _, err = s.BoardDelete(t.Context(), BoardDeleteInput{Name: "b"}); err != nil {
		t.Errorf("delete without claims: %v", err)
	}
}

// SPEC §6.13
func TestNoMCPDependency(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatal(err)
	}

	if strings.Contains(string(out), "modelcontextprotocol") {
		t.Error("the library depends on the MCP SDK")
	}
}

func TestDefaultPath(t *testing.T) {
	for _, v := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE"} {
		t.Setenv(v, "") // restored after the test
		os.Unsetenv(v)
	}

	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CEILING_DIRECTORIES", dir)
	t.Chdir(dir)

	if path, pathErr := DefaultPath(); pathErr == nil {
		t.Errorf("got %s outside a repo, want an error", path)
	}

	repo, worktree := filepath.Join(dir, "repo"), filepath.Join(dir, "worktree")
	for _, args := range [][]string{
		{"init", "-q", repo},
		{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
		{"-C", repo, "worktree", "add", "-q", worktree},
	} {
		if out, gitErr := exec.Command("git", args...).CombinedOutput(); gitErr != nil {
			t.Fatalf("git %v: %v: %s", args, gitErr, out)
		}
	}

	sub := filepath.Join(repo, "sub")
	if err = os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	for _, d := range []string{repo, sub, worktree} {
		t.Chdir(d)

		if got, pathErr := DefaultPath(); pathErr != nil || got != filepath.Join(repo, ".git", "shortribs.db") {
			t.Errorf("in %s: got %s, %v", d, got, pathErr)
		}
	}
}
