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
	"strings"
	"testing"
)

// TestMain lets tests re-execute this binary as a separate agent process.
func TestMain(m *testing.M) {
	if os.Getenv("AI_TICKET_TEST_CHILD") == "" {
		os.Exit(m.Run())
	}
	if err := addBlockersChild(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func openTest(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func newStore(t *testing.T, boards ...string) *Store {
	t.Helper()
	// The odd name checks that the path is escaped in the SQLite URI.
	s := openTest(t, filepath.Join(t.TempDir(), "a ?#%41.db"))
	for _, b := range boards {
		if _, err := s.BoardCreate(t.Context(), BoardCreateInput{b}); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func create(t *testing.T, s *Store, board string, blockedBy ...int64) int64 {
	t.Helper()
	tk, err := s.TicketCreate(t.Context(), TicketCreateInput{Board: board, Title: "t", Body: "b", BlockedBy: blockedBy})
	if err != nil {
		t.Fatal(err)
	}
	return tk.ID
}

func get(t *testing.T, s *Store, id int64) FullTicket {
	t.Helper()
	tk, err := s.TicketGet(t.Context(), TicketGetInput{id})
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func exec1(t *testing.T, s *Store, query string, args ...any) {
	t.Helper()
	if _, err := s.db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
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

// Closing and claiming are simulated in SQL until those operations exist.
func TestStates(t *testing.T) {
	s := newStore(t, "a", "empty")
	closed, claimed := create(t, s, "a"), create(t, s, "a")
	ready, blocked := create(t, s, "a", closed), create(t, s, "a", closed, claimed)
	exec1(t, s, `UPDATE tickets SET closed_at = created_at, resolution = 'done' WHERE id = ?`, closed)
	exec1(t, s, `UPDATE tickets SET claimed_by = 'impl-1' WHERE id = ?`, claimed)

	for state, id := range map[State]int64{Closed: closed, Claimed: claimed, Ready: ready, Blocked: blocked} {
		out, err := s.TicketList(t.Context(), TicketListInput{"a", state})
		if err != nil || len(out.Tickets) != 1 || out.Tickets[0].ID != id || out.Tickets[0].State != state {
			t.Errorf("list %s: %+v, %v; want ticket %d", state, out, err, id)
		}
	}
	all, err := s.TicketList(t.Context(), TicketListInput{Board: "a"})
	if err != nil || len(all.Tickets) != 4 || all.Tickets[0].Body != "" {
		t.Errorf("list all: %+v, %v", all, err)
	}
	_, err = s.TicketList(t.Context(), TicketListInput{"a", "open"})
	wantErr(t, err, "invalid state")
	_, err = s.TicketList(t.Context(), TicketListInput{Board: "nope"})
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
	if c := get(t, s, closed); c.ClosedAt == nil || !c.ClosedAt.Equal(c.CreatedAt) || c.CreatedAt.IsZero() {
		t.Errorf("timestamps: %+v", c)
	}

	title := "x"
	_, err = s.TicketUpdate(t.Context(), TicketUpdateInput{ID: closed, Title: &title})
	wantErr(t, err, "closed")
}

func TestCreateAndUpdate(t *testing.T) {
	s := newStore(t, "a", "b")
	_, err := s.TicketCreate(t.Context(), TicketCreateInput{Board: "a", Title: " "})
	wantErr(t, err, "title is required")
	_, err = s.TicketCreate(t.Context(), TicketCreateInput{Board: "nope", Title: "t"})
	wantErr(t, err, "not found")

	one, two, other := create(t, s, "a"), create(t, s, "a"), create(t, s, "b")
	_, err = s.TicketCreate(t.Context(), TicketCreateInput{Board: "a", Title: "t", BlockedBy: []int64{one, other}})
	wantErr(t, err, "on board")
	_, err = s.TicketCreate(t.Context(), TicketCreateInput{Board: "a", Title: "t", BlockedBy: []int64{99}})
	wantErr(t, err, "ticket 99 not found")
	if all, _ := s.TicketList(t.Context(), TicketListInput{Board: "a"}); len(all.Tickets) != 2 {
		t.Errorf("a refused create left a ticket behind: %+v", all)
	}

	title, empty := "new", ""
	before := get(t, s, two)
	got, err := s.TicketUpdate(t.Context(), TicketUpdateInput{ID: two, Title: &title, AddBlockers: []int64{one, one}})
	if err != nil || got.Title != "new" || got.Body != "b" || !reflect.DeepEqual(got.BlockedBy, []int64{one}) ||
		!got.UpdatedAt.After(before.UpdatedAt) || !got.CreatedAt.Equal(before.CreatedAt) {
		t.Errorf("update: %+v, %v", got, err)
	}
	got, err = s.TicketUpdate(t.Context(), TicketUpdateInput{ID: two, Body: &empty, RemoveBlockers: []int64{one}})
	if err != nil || got.Title != "new" || got.Body != "" || got.BlockedBy == nil || len(got.BlockedBy) != 0 {
		t.Errorf("update: %+v, %v", got, err)
	}
	_, err = s.TicketUpdate(t.Context(), TicketUpdateInput{ID: two, Title: &empty})
	wantErr(t, err, "title is required")
	_, err = s.TicketUpdate(t.Context(), TicketUpdateInput{ID: two, AddBlockers: []int64{other}})
	wantErr(t, err, "on board")
	_, err = s.TicketUpdate(t.Context(), TicketUpdateInput{ID: 99})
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
		_, err := s.TicketUpdate(t.Context(), TicketUpdateInput{ID: one, AddBlockers: []int64{free, blocker}})
		wantErr(t, err, "cycle")
	}
	_, err := s.TicketCreate(t.Context(), TicketCreateInput{Board: "a", Title: "t", BlockedBy: []int64{free + 1}})
	wantErr(t, err, "cycle")
	if after := graph(); !reflect.DeepEqual(before, after) {
		t.Errorf("graph changed from %v to %v", before, after)
	}
}

func TestIDsNotReused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.db")
	s := openTest(t, path)
	if _, err := s.BoardCreate(t.Context(), BoardCreateInput{"a"}); err != nil {
		t.Fatal(err)
	}
	create(t, s, "a")
	last := create(t, s, "a")
	exec1(t, s, `DELETE FROM boards`)
	s = openTest(t, path)
	if _, err := s.BoardCreate(t.Context(), BoardCreateInput{"a"}); err != nil {
		t.Fatal(err)
	}
	if id := create(t, s, "a"); id <= last {
		t.Errorf("id %d reused, last was %d", id, last)
	}
}

func addBlockersChild(path, input string) error {
	var in TicketUpdateInput
	if err := json.Unmarshal([]byte(input), &in); err != nil {
		return err
	}
	io.Copy(io.Discard, os.Stdin) // wait until the parent has started every process
	s, err := Open(path)
	if err != nil {
		return err
	}
	defer s.Close()
	for _, b := range in.AddBlockers {
		if _, err := s.TicketUpdate(context.Background(), TicketUpdateInput{ID: in.ID, AddBlockers: []int64{b}}); err != nil {
			return err
		}
	}
	return nil
}

// SPEC §6.2
func TestConcurrentBlockersFromProcesses(t *testing.T) {
	const processes, perProcess = 8, 10
	path := filepath.Join(t.TempDir(), "x.db")
	s := openTest(t, path)
	if _, err := s.BoardCreate(t.Context(), BoardCreateInput{"a"}); err != nil {
		t.Fatal(err)
	}
	target := create(t, s, "a")
	start, release, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer start.Close()
	defer release.Close()

	var want []int64
	var cmds []*exec.Cmd
	for range processes {
		in := TicketUpdateInput{ID: target}
		for range perProcess {
			in.AddBlockers = append(in.AddBlockers, create(t, s, "a"))
		}
		want = append(want, in.AddBlockers...)
		arg, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], path, string(arg))
		cmd.Env = append(os.Environ(), "AI_TICKET_TEST_CHILD=1")
		cmd.Stdin, cmd.Stderr = start, new(bytes.Buffer)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds = append(cmds, cmd)
	}
	release.Close()
	for _, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Errorf("child: %v: %s", err, cmd.Stderr)
		}
	}
	if got := get(t, s, target).BlockedBy; !reflect.DeepEqual(got, want) {
		t.Errorf("got blockers %v, want %v", got, want)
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
	if path, err := DefaultPath(); err == nil {
		t.Errorf("got %s outside a repo, want an error", path)
	}

	repo, worktree := filepath.Join(dir, "repo"), filepath.Join(dir, "worktree")
	for _, args := range [][]string{
		{"init", "-q", repo},
		{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "x"},
		{"-C", repo, "worktree", "add", "-q", worktree},
	} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	sub := filepath.Join(repo, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{repo, sub, worktree} {
		t.Chdir(d)
		if got, err := DefaultPath(); err != nil || got != filepath.Join(repo, ".git", "ai-ticket.db") {
			t.Errorf("in %s: got %s, %v", d, got, err)
		}
	}
}
