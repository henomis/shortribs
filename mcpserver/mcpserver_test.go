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

package mcpserver

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	ticket "github.com/henomis/shortribs"
)

type args = map[string]any

func connect(t *testing.T) *mcp.ClientSession {
	t.Helper()

	store, err := ticket.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { store.Close() })

	server := mcp.NewServer(&mcp.Implementation{Name: "test"}, nil)
	Register(server, store)

	clientEnd, serverEnd := mcp.NewInMemoryTransports()
	if _, err = server.Connect(t.Context(), serverEnd, nil); err != nil {
		t.Fatal(err)
	}

	session, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(t.Context(), clientEnd, nil)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { session.Close() })

	return session
}

// text calls a tool and returns its text content, which must be an error if wantErr.
func text(t *testing.T, s *mcp.ClientSession, wantErr bool, tool string, in args) string {
	t.Helper()

	res, err := s.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: in})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}

	got := res.Content[0].(*mcp.TextContent).Text
	if res.IsError != wantErr {
		t.Fatalf("%s: IsError = %v: %s", tool, res.IsError, got)
	}

	return got
}

func call[Out any](t *testing.T, s *mcp.ClientSession, tool string, in args) Out {
	t.Helper()

	var out Out
	if err := json.Unmarshal([]byte(text(t, s, false, tool, in)), &out); err != nil {
		t.Fatalf("%s: %v", tool, err)
	}

	return out
}

func TestTools(t *testing.T) {
	// The fields of each tool, required ones marked with *, sorted.
	want := map[string]string{
		"board_create":   "name*",
		"board_list":     "",
		"board_delete":   "force name*",
		"ticket_create":  "blocked_by board* body title*",
		"ticket_update":  "add_blockers body id* remove_blockers title",
		"ticket_list":    "board* state",
		"ticket_get":     "id*",
		"ticket_claim":   "agent* board id",
		"ticket_release": "id*",
		"ticket_close":   "agent* id* resolution*",
	}

	res, err := connect(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}

	for _, tool := range res.Tools {
		if tool.Description == "" {
			t.Errorf("%s has no description", tool.Name)
		}

		if tool.Name == "board_delete" && !strings.Contains(tool.Description, "ask a human, and get a yes for this specific board") {
			t.Errorf("board_delete does not require a human's yes: %s", tool.Description)
		}

		var schema struct {
			Properties map[string]struct{ Description string }
			Required   []string
		}

		data, jsonErr := json.Marshal(tool.InputSchema)
		if jsonErr != nil {
			t.Fatal(jsonErr)
		}

		if jsonErr = json.Unmarshal(data, &schema); jsonErr != nil {
			t.Fatal(jsonErr)
		}

		fields := slices.Sorted(maps.Keys(schema.Properties))
		for i, name := range fields {
			if schema.Properties[name].Description == "" {
				t.Errorf("%s: field %s has no description", tool.Name, name)
			}

			if slices.Contains(schema.Required, name) {
				fields[i] += "*"
			}
		}

		got[tool.Name] = strings.Join(fields, " ")
	}

	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
}

func TestEveryTool(t *testing.T) {
	s := connect(t)
	if b := call[ticket.Board](t, s, "board_create", args{"name": "b"}); b.Name != "b" {
		t.Errorf("board_create: %+v", b)
	}

	first := call[ticket.Ticket](t, s, "ticket_create", args{"board": "b", "title": "first", "body": "do it"})

	second := call[ticket.Ticket](t, s, "ticket_create", args{"board": "b", "title": "second", "blocked_by": []int64{first.ID}})
	if first.State != ticket.Ready || second.State != ticket.Blocked {
		t.Errorf("ticket_create: %+v, %+v", first, second)
	}

	up := call[ticket.Ticket](t, s, "ticket_update", args{"id": second.ID, "title": "renamed", "remove_blockers": []int64{first.ID}})
	if up.Title != "renamed" || up.State != ticket.Ready {
		t.Errorf("ticket_update: %+v", up)
	}

	call[ticket.Ticket](t, s, "ticket_update", args{"id": second.ID, "add_blockers": []int64{first.ID}})

	c := call[ticket.ClaimOutput](t, s, "ticket_claim", args{"board": "b", "agent": "a"})
	if c.Ticket == nil || c.Ticket.ID != first.ID || c.Ticket.Body != "do it" || c.Counts != (ticket.Counts{Blocked: 1, Claimed: 1}) {
		t.Errorf("ticket_claim by board: %+v", c)
	}
	// The raw text, because the tool descriptions promise "ticket" and "now_ready" to agents.
	none := text(t, s, false, "ticket_claim", args{"board": "b", "agent": "other"})
	if !strings.Contains(none, `"ticket":null`) || !strings.Contains(none, `"blocked":1`) || !strings.Contains(none, `"claimed":1`) {
		t.Errorf("ticket_claim with nothing ready: %s", none)
	}

	if r := call[ticket.Ticket](t, s, "ticket_release", args{"id": first.ID}); r.State != ticket.Ready {
		t.Errorf("ticket_release: %+v", r)
	}

	if c = call[ticket.ClaimOutput](t, s, "ticket_claim", args{"id": first.ID, "agent": "a"}); c.Ticket == nil || c.Ticket.ClaimedBy != "a" {
		t.Errorf("ticket_claim by id: %+v", c)
	}

	raw := text(t, s, false, "ticket_close", args{"id": first.ID, "agent": "a", "resolution": "did it"})

	var done ticket.CloseOutput
	if err := json.Unmarshal([]byte(raw), &done); err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(raw, `"now_ready":[`) || done.Ticket.ClosedAt == nil || len(done.NowReady) != 1 || done.NowReady[0].ID != second.ID {
		t.Errorf("ticket_close: %s", raw)
	}

	full := call[ticket.FullTicket](t, s, "ticket_get", args{"id": second.ID})
	if full.ID != second.ID || len(full.Blockers) != 1 || full.Blockers[0].Resolution != "did it" {
		t.Errorf("ticket_get: %+v", full)
	}

	l := call[ticket.ListOutput](t, s, "ticket_list", args{"board": "b", "state": "ready"})
	if len(l.Tickets) != 1 || l.Tickets[0].ID != second.ID {
		t.Errorf("ticket_list: %+v", l)
	}

	boards := call[ticket.BoardListOutput](t, s, "board_list", nil)
	if want := []ticket.Board{{Name: "b", Counts: ticket.Counts{Ready: 1, Closed: 1}}}; !reflect.DeepEqual(boards.Boards, want) {
		t.Errorf("board_list: %+v", boards)
	}

	if d := call[ticket.BoardDeleteOutput](t, s, "board_delete", args{"name": "b"}); d.Name != "b" {
		t.Errorf("board_delete: %+v", d)
	}

	if got := text(t, s, false, "board_list", nil); got != `{"boards":[]}` {
		t.Errorf("board_list when empty: %s", got)
	}
}

// The raw text, because decoding into a type without a body would hide one.
func TestOnlyGetAndClaimReturnBody(t *testing.T) {
	s := connect(t)
	text(t, s, false, "board_create", args{"name": "b"})

	for _, c := range []struct {
		tool string
		in   args
		want bool
	}{
		{"ticket_create", args{"board": "b", "title": "first", "body": "do it"}, false},
		{"ticket_create", args{"board": "b", "title": "second", "body": "do it", "blocked_by": []int64{1}}, false},
		{"ticket_update", args{"id": 1, "body": "do it well"}, false},
		{"ticket_list", args{"board": "b"}, false},
		{"ticket_get", args{"id": 1}, true},
		{"ticket_claim", args{"id": 1, "agent": "a"}, true},
		{"ticket_release", args{"id": 1}, false},
		{"ticket_close", args{"id": 1, "agent": "a", "resolution": "did it"}, false},
	} {
		got := text(t, s, false, c.tool, c.in)
		if strings.Contains(got, `"body":"do it well"`) != c.want || strings.Contains(got, "do it") != c.want {
			t.Errorf("%s: want body %v: %s", c.tool, c.want, got)
		}

		if c.tool == "ticket_close" && !strings.Contains(got, `"now_ready":[{"`) {
			t.Errorf("ticket_close made nothing ready: %s", got)
		}
	}
}

func TestLibraryErrorIsToolError(t *testing.T) {
	if got := text(t, connect(t), true, "ticket_get", args{"id": 7}); got != "ticket 7 not found" {
		t.Errorf("got %q", got)
	}
}
