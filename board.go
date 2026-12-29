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
	"fmt"
	"regexp"
	"strings"
)

var boardName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Counts is the number of Tickets of a Board in each State.
type Counts struct {
	Ready   int `json:"ready"`
	Blocked int `json:"blocked"`
	Claimed int `json:"claimed"`
	Closed  int `json:"closed"`
}

// Board is the set of Tickets for one feature.
type Board struct {
	Name   string `json:"name"`
	Counts Counts `json:"counts"`
}

// BoardCreateInput has the name of the new Board.
//
//nolint:lll // a struct tag cannot be split
type BoardCreateInput struct {
	Name string `json:"name" jsonschema:"new board name: lowercase letters, digits, '.', '_' and '-', starting with a letter or digit"`
}

// BoardCreate creates an empty Board. The name must be new.
func (s *Store) BoardCreate(ctx context.Context, in BoardCreateInput) (Board, error) {
	if !boardName.MatchString(in.Name) {
		return Board{}, fmt.Errorf("invalid board name %q: use lowercase letters, digits, '.', '_' and '-', "+
			"starting with a letter or digit", in.Name)
	}

	err := s.tx(ctx, func(tx *sql.Tx) error {
		exists, err := boardExists(ctx, tx, in.Name)
		if err != nil {
			return err
		}

		if exists {
			return fmt.Errorf("board %q already exists", in.Name)
		}

		_, err = tx.ExecContext(ctx, `INSERT INTO boards (name) VALUES (?)`, in.Name)

		return err
	})
	if err != nil {
		return Board{}, err
	}

	return Board{Name: in.Name}, nil
}

// BoardListInput is empty: all Boards are listed.
type BoardListInput struct{}

// BoardListOutput has all Boards.
type BoardListOutput struct {
	Boards []Board `json:"boards"`
}

// BoardList returns all Boards, sorted by name.
func (s *Store) BoardList(ctx context.Context, _ BoardListInput) (BoardListOutput, error) {
	var out BoardListOutput

	err := s.tx(ctx, func(tx *sql.Tx) error {
		var err error

		out.Boards, err = queryBoards(ctx, tx, `true`)

		return err
	})
	if err != nil {
		return BoardListOutput{}, err
	}

	return out, nil
}

// BoardDeleteInput names the Board to delete. Force deletes it even if it has Claims.
type BoardDeleteInput struct {
	Name  string `json:"name" jsonschema:"board to delete"`
	Force bool   `json:"force,omitempty" jsonschema:"delete even if agents still hold claims on the board"`
}

// BoardDeleteOutput has the name of the deleted Board.
type BoardDeleteOutput struct {
	Name string `json:"name"`
}

// BoardDelete permanently deletes a Board and all its Tickets. An agent must
// ask a human, and get a yes for this Board, before calling it. It is refused
// while the Board has Claims, unless Force is set.
func (s *Store) BoardDelete(ctx context.Context, in BoardDeleteInput) (BoardDeleteOutput, error) {
	err := s.tx(ctx, func(tx *sql.Tx) error {
		if err := requireBoard(ctx, tx, in.Name); err != nil {
			return err
		}

		claimed, err := queryTickets(ctx, tx, `board = ? AND state = 'claimed'`, in.Name)
		if err != nil {
			return err
		}

		if len(claimed) > 0 && !in.Force {
			var claims []string
			for _, t := range claimed {
				claims = append(claims, fmt.Sprintf("ticket %d by %q", t.ID, t.ClaimedBy))
			}

			return fmt.Errorf("board %q has claims, use force to delete it anyway: %s", in.Name, strings.Join(claims, ", "))
		}

		_, err = tx.ExecContext(ctx, `DELETE FROM boards WHERE name = ?`, in.Name)

		return err
	})
	if err != nil {
		return BoardDeleteOutput{}, err
	}

	return BoardDeleteOutput{in.Name}, nil
}

// queryBoards returns the Boards that match the SQL condition where, sorted by name.
func queryBoards(ctx context.Context, tx *sql.Tx, where string, args ...any) ([]Board, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT b.name,
			count(*) FILTER (WHERE t.state = 'ready'),
			count(*) FILTER (WHERE t.state = 'blocked'),
			count(*) FILTER (WHERE t.state = 'claimed'),
			count(*) FILTER (WHERE t.state = 'closed')
		FROM boards b LEFT JOIN `+ticketsWithState+` t ON t.board = b.name
		WHERE `+where+` GROUP BY b.name ORDER BY b.name`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	bs := []Board{}

	for rows.Next() {
		var b Board
		if err = rows.Scan(&b.Name, &b.Counts.Ready, &b.Counts.Blocked, &b.Counts.Claimed, &b.Counts.Closed); err != nil {
			return nil, err
		}

		bs = append(bs, b)
	}

	return bs, rows.Err()
}

func boardExists(ctx context.Context, tx *sql.Tx, name string) (exists bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM boards WHERE name = ?)`, name).Scan(&exists)
	return exists, err
}

func requireBoard(ctx context.Context, tx *sql.Tx, name string) error {
	exists, err := boardExists(ctx, tx, name)
	if err == nil && !exists {
		err = fmt.Errorf("board %q not found", name)
	}

	return err
}
