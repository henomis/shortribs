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
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// State is derived from a Ticket's data and never stored.
type State string

// The States of a Ticket.
const (
	Ready   State = "ready"
	Blocked State = "blocked"
	Claimed State = "claimed"
	Closed  State = "closed"
)

// ticketsWithState is the only place where State is derived.
const ticketsWithState = `(
	SELECT *, CASE
		WHEN closed_at IS NOT NULL THEN 'closed'
		WHEN claimed_by IS NOT NULL THEN 'claimed'
		WHEN EXISTS (
			SELECT 1 FROM blockers JOIN tickets b ON b.id = blocker_id
			WHERE ticket_id = tickets.id AND b.closed_at IS NULL
		) THEN 'blocked'
		ELSE 'ready'
	END AS state
	FROM tickets)`

// Ticket is a unit of work on a Board, without its body: see FullTicket.
type Ticket struct {
	ID         int64      `json:"id"`
	Board      string     `json:"board"`
	Title      string     `json:"title"`
	State      State      `json:"state"`
	BlockedBy  []int64    `json:"blocked_by"`
	ClaimedBy  string     `json:"claimed_by,omitempty"`
	Resolution string     `json:"resolution,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	UpdatedAt  time.Time  `json:"updated_at"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
}

// Blocker is what the holder of a Ticket needs to know about one of its Blockers.
type Blocker struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	State      State  `json:"state"`
	Resolution string `json:"resolution,omitempty"`
}

// FullTicket is a Ticket with its body and the details of its Blockers.
type FullTicket struct {
	Ticket

	Body     string    `json:"body,omitempty"`
	Blockers []Blocker `json:"blockers"`
}

// CreateInput describes the new Ticket.
//
//nolint:lll // a struct tag cannot be split
type CreateInput struct {
	Board     string  `json:"board" jsonschema:"name of an existing board"`
	Title     string  `json:"title" jsonschema:"short summary of the work"`
	Body      string  `json:"body,omitempty" jsonschema:"markdown with everything needed to do the work, including acceptance criteria"`
	BlockedBy []int64 `json:"blocked_by,omitempty" jsonschema:"ids of tickets on the same board that must be closed before this one can be claimed"`
}

// TicketCreate adds a Ticket to an existing Board.
func (s *Store) TicketCreate(ctx context.Context, in CreateInput) (Ticket, error) {
	if err := checkRequired("title", in.Title); err != nil {
		return Ticket{}, err
	}

	var t Ticket

	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := requireBoard(ctx, tx, in.Board); err != nil {
			return err
		}

		now := time.Now().UTC()

		res, err := tx.ExecContext(ctx,
			`INSERT INTO tickets (board, title, body, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			in.Board, in.Title, in.Body, now, now)
		if err != nil {
			return err
		}

		id, err := res.LastInsertId()
		if err != nil {
			return err
		}

		if err = addBlockers(ctx, tx, id, in.Board, in.BlockedBy); err != nil {
			return err
		}

		t, err = getTicket(ctx, tx, id)

		return err
	})
	if err != nil {
		return Ticket{}, err
	}

	return t, nil
}

// UpdateInput changes only the fields that are set.
//
//nolint:lll // a struct tag cannot be split
type UpdateInput struct {
	ID             int64   `json:"id" jsonschema:"ticket to edit"`
	Title          *string `json:"title,omitempty" jsonschema:"new title"`
	Body           *string `json:"body,omitempty" jsonschema:"new body, replaces the whole old one"`
	AddBlockers    []int64 `json:"add_blockers,omitempty" jsonschema:"ids of tickets on the same board that must be closed before this one can be claimed"`
	RemoveBlockers []int64 `json:"remove_blockers,omitempty" jsonschema:"ids of tickets that must no longer block this one"`
}

// TicketUpdate edits an open Ticket. Blockers are removed before others are
// added. Adding a present Blocker or removing an absent one has no effect.
// Adding an open Blocker to a claimed Ticket Releases its Claim.
func (s *Store) TicketUpdate(ctx context.Context, in UpdateInput) (Ticket, error) {
	if in.Title != nil {
		if err := checkRequired("title", *in.Title); err != nil {
			return Ticket{}, err
		}
	}

	var t Ticket

	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if t, err = getTicket(ctx, tx, in.ID); err != nil {
			return err
		}

		if t.State == Closed {
			return fmt.Errorf("ticket %d is closed and cannot be edited: create a new one", in.ID)
		}

		_, err = tx.ExecContext(ctx,
			`UPDATE tickets SET title = COALESCE(?, title), body = COALESCE(?, body), updated_at = ? WHERE id = ?`,
			in.Title, in.Body, time.Now().UTC(), in.ID)
		if err != nil {
			return err
		}

		for _, b := range in.RemoveBlockers {
			if _, err = tx.ExecContext(ctx,
				`DELETE FROM blockers WHERE ticket_id = ? AND blocker_id = ?`, in.ID, b); err != nil {
				return err
			}
		}

		if err = addBlockers(ctx, tx, in.ID, t.Board, in.AddBlockers); err != nil {
			return err
		}

		open, err := openBlockers(ctx, tx, in.ID)
		if err != nil {
			return err
		}

		if len(open) > 0 {
			if _, err = tx.ExecContext(ctx, `UPDATE tickets SET claimed_by = NULL WHERE id = ?`, in.ID); err != nil {
				return err
			}
		}

		t, err = getTicket(ctx, tx, in.ID)

		return err
	})
	if err != nil {
		return Ticket{}, err
	}

	return t, nil
}

// ListInput selects the Tickets of a Board, of all States if State is empty.
//
//nolint:lll // a struct tag cannot be split
type ListInput struct {
	Board string `json:"board" jsonschema:"board name"`
	State State  `json:"state,omitempty" jsonschema:"only tickets in this state: ready (can be claimed), blocked (waits for open blockers), claimed (an agent works on it) or closed; all if omitted"`
}

// ListOutput has the Tickets, without their bodies.
type ListOutput struct {
	Tickets []Ticket `json:"tickets"`
}

// TicketList returns the Tickets of a Board without their bodies, oldest
// first, optionally only those in one State.
func (s *Store) TicketList(ctx context.Context, in ListInput) (ListOutput, error) {
	switch in.State {
	case "", Ready, Blocked, Claimed, Closed:
	default:
		return ListOutput{}, fmt.Errorf("invalid state %q: use ready, blocked, claimed or closed", in.State)
	}

	var out ListOutput

	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := requireBoard(ctx, tx, in.Board); err != nil {
			return err
		}

		var err error

		out.Tickets, err = queryTickets(ctx, tx, `board = ? AND ? IN ('', state)`, in.Board, in.State)

		return err
	})
	if err != nil {
		return ListOutput{}, err
	}

	return out, nil
}

// GetInput names the Ticket to read.
type GetInput struct {
	ID int64 `json:"id" jsonschema:"ticket to read"`
}

// TicketGet returns one Ticket with its body and its Blockers' Resolutions.
func (s *Store) TicketGet(ctx context.Context, in GetInput) (FullTicket, error) {
	var t FullTicket

	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error

		t, err = getFullTicket(ctx, tx, in.ID)

		return err
	})
	if err != nil {
		return FullTicket{}, err
	}

	return t, nil
}

// ClaimInput names either one Ticket or a Board to take the next Ticket from.
//
//nolint:lll // a struct tag cannot be split
type ClaimInput struct {
	ID    *int64 `json:"id,omitempty" jsonschema:"claim this ticket, which must be ready; do not pass board"`
	Board string `json:"board,omitempty" jsonschema:"claim the oldest ready ticket of this board; do not pass id"`
	Agent string `json:"agent" jsonschema:"your own agent name, different from every other agent's; use the same one to close the ticket"`
}

// ClaimOutput has no Ticket if none is ready. Counts, taken after the
// Claim, then tell a finished Board from one where others are still working.
type ClaimOutput struct {
	Ticket *FullTicket `json:"ticket"`
	Counts Counts      `json:"counts"`
}

// TicketClaim Claims the given Ticket, which must be ready, or the oldest
// ready Ticket of the given Board. An agent holds at most one Claim per Board.
func (s *Store) TicketClaim(ctx context.Context, in ClaimInput) (ClaimOutput, error) {
	if err := checkRequired("agent", in.Agent); err != nil {
		return ClaimOutput{}, err
	}

	if (in.ID == nil) == (in.Board == "") {
		return ClaimOutput{}, errors.New("either id or board is required, not both")
	}

	var out ClaimOutput

	err := s.tx(ctx, func(tx *sql.Tx) error {
		board := in.Board

		var (
			t   Ticket
			err error
		)
		if in.ID != nil {
			t, err = getTicket(ctx, tx, *in.ID)
			board = t.Board
		} else {
			err = requireBoard(ctx, tx, board)
		}

		if err != nil {
			return err
		}

		held, err := queryTickets(ctx, tx, `board = ? AND state = 'claimed' AND claimed_by = ?`, board, in.Agent)
		if err != nil {
			return err
		}

		if len(held) > 0 {
			return fmt.Errorf("agent %q already holds ticket %d on board %q: close or release it first",
				in.Agent, held[0].ID, board)
		}

		if in.ID != nil {
			if err = requireReady(ctx, tx, t); err != nil {
				return err
			}
		} else {
			var ready []Ticket
			if ready, err = queryTickets(ctx, tx, `board = ? AND state = 'ready'`, board); err != nil {
				return err
			}

			if len(ready) > 0 {
				t = ready[0]
			}
		}

		if t.ID != 0 {
			if _, err = tx.ExecContext(ctx,
				`UPDATE tickets SET claimed_by = ?, updated_at = ? WHERE id = ?`, in.Agent, time.Now().UTC(), t.ID); err != nil {
				return err
			}

			out.Ticket = new(FullTicket)
			if *out.Ticket, err = getFullTicket(ctx, tx, t.ID); err != nil {
				return err
			}
		}

		boards, err := queryBoards(ctx, tx, `b.name = ?`, board)
		if err != nil {
			return err
		}

		out.Counts = boards[0].Counts

		return nil
	})
	if err != nil {
		return ClaimOutput{}, err
	}

	return out, nil
}

// ReleaseInput names the claimed Ticket.
type ReleaseInput struct {
	ID int64 `json:"id" jsonschema:"claimed ticket to release"`
}

// TicketRelease gives up the Claim on a Ticket, whoever holds it.
func (s *Store) TicketRelease(ctx context.Context, in ReleaseInput) (Ticket, error) {
	var t Ticket

	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error
		if t, err = getTicket(ctx, tx, in.ID); err != nil {
			return err
		}

		if t.State != Claimed {
			return fmt.Errorf("ticket %d is not claimed, it is %s", in.ID, t.State)
		}

		if _, err = tx.ExecContext(ctx,
			`UPDATE tickets SET claimed_by = NULL, updated_at = ? WHERE id = ?`, time.Now().UTC(), in.ID); err != nil {
			return err
		}

		t, err = getTicket(ctx, tx, in.ID)

		return err
	})
	if err != nil {
		return Ticket{}, err
	}

	return t, nil
}

// CloseInput names the Ticket, the agent that holds its Claim, if any, and the Resolution.
//
//nolint:lll // a struct tag cannot be split
type CloseInput struct {
	ID         int64  `json:"id" jsonschema:"ticket to close"`
	Agent      string `json:"agent" jsonschema:"name of the agent that holds the claim; your own if the ticket is not claimed"`
	Resolution string `json:"resolution" jsonschema:"short note on what was done, or why nothing was needed; agents working on dependent tickets read it"`
}

// CloseOutput has the closed Ticket and those that this close made ready.
type CloseOutput struct {
	Ticket   Ticket   `json:"ticket"`
	NowReady []Ticket `json:"now_ready"`
}

// TicketClose closes a Ticket for good. The Ticket must be Claimed by the
// agent, or ready. Closing ends the Claim.
func (s *Store) TicketClose(ctx context.Context, in CloseInput) (CloseOutput, error) {
	if err := checkRequired("agent", in.Agent); err != nil {
		return CloseOutput{}, err
	}

	if err := checkRequired("resolution", in.Resolution); err != nil {
		return CloseOutput{}, err
	}

	var out CloseOutput

	err := s.tx(ctx, func(tx *sql.Tx) error {
		t, err := getTicket(ctx, tx, in.ID)
		if err != nil {
			return err
		}

		if t.ClaimedBy != in.Agent {
			if err = requireReady(ctx, tx, t); err != nil {
				return err
			}
		}

		now := time.Now().UTC()

		_, err = tx.ExecContext(ctx,
			`UPDATE tickets SET claimed_by = NULL, resolution = ?, updated_at = ?, closed_at = ? WHERE id = ?`,
			in.Resolution, now, now, in.ID)
		if err != nil {
			return err
		}

		if out.Ticket, err = getTicket(ctx, tx, in.ID); err != nil {
			return err
		}
		// This Blocker was open until now, so none of its dependents was ready before.
		out.NowReady, err = queryTickets(ctx, tx,
			`state = 'ready' AND id IN (SELECT ticket_id FROM blockers WHERE blocker_id = ?)`, in.ID)

		return err
	})
	if err != nil {
		return CloseOutput{}, err
	}

	return out, nil
}

// requireReady returns an error that says why t is not ready.
func requireReady(ctx context.Context, tx *sql.Tx, t Ticket) error {
	switch t.State {
	case Closed:
		return fmt.Errorf("ticket %d is already closed", t.ID)
	case Claimed:
		return fmt.Errorf("ticket %d is claimed by %q", t.ID, t.ClaimedBy)
	case Blocked:
		open, err := openBlockers(ctx, tx, t.ID)
		if err != nil {
			return err
		}

		return fmt.Errorf("ticket %d is blocked by open tickets %v", t.ID, open)
	case Ready:
	}

	return nil
}

func openBlockers(ctx context.Context, tx *sql.Tx, id int64) ([]int64, error) {
	ts, err := queryTickets(ctx, tx,
		`state != 'closed' AND id IN (SELECT blocker_id FROM blockers WHERE ticket_id = ?)`, id)
	if err != nil {
		return nil, err
	}

	var ids []int64
	for _, t := range ts {
		ids = append(ids, t.ID)
	}

	return ids, nil
}

func checkRequired(field, value string) error {
	if strings.TrimSpace(value) == "" {
		return fmt.Errorf("%s is required", field)
	}

	return nil
}

// addBlockers makes each of blockers block the Ticket id, which is on board.
func addBlockers(ctx context.Context, tx *sql.Tx, id int64, board string, blockers []int64) error {
	for _, blocker := range blockers {
		b, err := getTicket(ctx, tx, blocker)
		if err != nil {
			return fmt.Errorf("blocker: %w", err)
		}

		if b.Board != board {
			return fmt.Errorf("ticket %d cannot block ticket %d: it is on board %q, not %q", blocker, id, b.Board, board)
		}

		var cycle bool

		err = tx.QueryRowContext(ctx, `
			WITH RECURSIVE upstream(id) AS (
				SELECT ?
				UNION
				SELECT blocker_id FROM blockers JOIN upstream ON ticket_id = upstream.id
			)
			SELECT EXISTS (SELECT 1 FROM upstream WHERE id = ?)`, blocker, id).Scan(&cycle)
		if err != nil {
			return err
		}

		if cycle {
			return fmt.Errorf("ticket %d cannot block ticket %d: it would create a cycle", blocker, id)
		}

		if _, err = tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO blockers (ticket_id, blocker_id) VALUES (?, ?)`, id, blocker); err != nil {
			return err
		}
	}

	return nil
}

func getTicket(ctx context.Context, tx *sql.Tx, id int64) (Ticket, error) {
	ts, err := queryTickets(ctx, tx, `id = ?`, id)
	if err != nil {
		return Ticket{}, err
	}

	if len(ts) == 0 {
		return Ticket{}, fmt.Errorf("ticket %d not found", id)
	}

	return ts[0], nil
}

func getFullTicket(ctx context.Context, tx *sql.Tx, id int64) (FullTicket, error) {
	t, err := getTicket(ctx, tx, id)
	if err != nil {
		return FullTicket{}, err
	}

	bs, err := queryTickets(ctx, tx, `id IN (SELECT blocker_id FROM blockers WHERE ticket_id = ?)`, id)
	if err != nil {
		return FullTicket{}, err
	}

	full := FullTicket{Ticket: t, Blockers: []Blocker{}}
	if err = tx.QueryRowContext(ctx, `SELECT body FROM tickets WHERE id = ?`, id).Scan(&full.Body); err != nil {
		return FullTicket{}, err
	}

	for _, b := range bs {
		full.Blockers = append(full.Blockers, Blocker{b.ID, b.Title, b.State, b.Resolution})
	}

	return full, nil
}

// queryTickets returns the Tickets that match the SQL condition where, oldest first.
func queryTickets(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Ticket, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, board, title, state, COALESCE(claimed_by, ''), COALESCE(resolution, ''),
			created_at, updated_at, closed_at,
			(SELECT json_group_array(blocker_id ORDER BY blocker_id) FROM blockers WHERE ticket_id = t.id)
		FROM `+ticketsWithState+` t WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	ts := []Ticket{}

	for rows.Next() {
		var (
			t         Ticket
			blockedBy []byte
		)
		if err = rows.Scan(&t.ID, &t.Board, &t.Title, &t.State, &t.ClaimedBy, &t.Resolution,
			&t.CreatedAt, &t.UpdatedAt, &t.ClosedAt, &blockedBy); err != nil {
			return nil, err
		}

		if err = json.Unmarshal(blockedBy, &t.BlockedBy); err != nil {
			return nil, err
		}

		ts = append(ts, t)
	}

	return ts, rows.Err()
}
