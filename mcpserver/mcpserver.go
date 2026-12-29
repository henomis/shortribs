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

// Package mcpserver offers the operations of the ticket library as MCP tools.
package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	ticket "github.com/henomis/ai-ticket"
)

// Register adds one tool per operation of store to server. The caller keeps
// ownership of both, and must not close store while server is in use.
func Register(server *mcp.Server, store *ticket.Store) {
	add(server, "board_create", store.BoardCreate,
		"Create an empty board: the set of tickets for one feature, shared by all agents working on this repo.")
	add(server, "board_list", store.BoardList,
		"List all boards with their number of ready, blocked, claimed and closed tickets.")
	add(server, "board_delete", store.BoardDelete,
		"Permanently delete a board and all its tickets. "+
			"Before calling this you MUST ask a human, and get a yes for this specific board. "+
			"Refused while agents hold claims on the board, unless force is set.")
	add(server, "ticket_create", store.TicketCreate,
		"Add a ticket, a unit of work that one agent can carry out, to a board.")
	add(server, "ticket_update", store.TicketUpdate,
		"Edit a ticket that is not closed. Only the given fields change. "+
			"Adding a blocker that is still open to a claimed ticket releases its claim.")
	add(server, "ticket_list", store.TicketList,
		"List the tickets of a board, oldest first, without their bodies. Use ticket_get to read one in full.")
	add(server, "ticket_get", store.TicketGet,
		"Read one ticket in full, with the state and resolution of each ticket that blocks it.")
	add(server, "ticket_claim", store.TicketClaim,
		"Claim a ticket before working on it, so that no other agent takes it. "+
			"Pass either id or board. You can hold one claim per board. "+
			"Returns the full ticket and the board's counts. If the board has no ready ticket, ticket is null: "+
			"the board is finished if ready, blocked and claimed are all 0, otherwise other agents are still working.")
	add(server, "ticket_release", store.TicketRelease,
		"Give up the claim on a ticket without closing it, so that another agent can claim it. "+
			"Works on any agent's claim: release another agent's only if that agent is dead, because claims never expire.")
	add(server, "ticket_close", store.TicketClose,
		"Close a ticket for good when its work is done or not needed. There is no reopen. "+
			"The ticket must be claimed by the given agent, or be ready. "+
			"If a blocked ticket is not needed, remove its blockers with ticket_update first. "+
			"Closing always unblocks dependent tickets, whatever the resolution says. "+
			"Returns it with now_ready, the tickets this made ready, all without their bodies.")
}

func add[In, Out any](server *mcp.Server, name string, op func(context.Context, In) (Out, error), description string) {
	mcp.AddTool(server, &mcp.Tool{Name: name, Description: description},
		func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
			out, err := op(ctx, in)
			return nil, out, err
		})
}
