package ticket

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
)

var boardName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// Counts is the number of Tickets of a Board in each State.
type Counts struct {
	Ready   int `json:"ready"`
	Blocked int `json:"blocked"`
	Claimed int `json:"claimed"`
	Closed  int `json:"closed"`
}

type Board struct {
	Name   string `json:"name"`
	Counts Counts `json:"counts"`
}

type BoardCreateInput struct {
	Name string `json:"name"`
}

// BoardCreate creates an empty Board. The name must be new.
func (s *Store) BoardCreate(ctx context.Context, in BoardCreateInput) (Board, error) {
	if !boardName.MatchString(in.Name) {
		return Board{}, fmt.Errorf("invalid board name %q: use lowercase letters, digits, '.', '_' and '-', starting with a letter or digit", in.Name)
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

type BoardListInput struct{}

type BoardListOutput struct {
	Boards []Board `json:"boards"`
}

// BoardList returns all Boards, sorted by name.
func (s *Store) BoardList(ctx context.Context, _ BoardListInput) (BoardListOutput, error) {
	out := BoardListOutput{Boards: []Board{}}
	err := s.tx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `
			SELECT b.name,
				count(*) FILTER (WHERE t.state = 'ready'),
				count(*) FILTER (WHERE t.state = 'blocked'),
				count(*) FILTER (WHERE t.state = 'claimed'),
				count(*) FILTER (WHERE t.state = 'closed')
			FROM boards b LEFT JOIN `+ticketsWithState+` t ON t.board = b.name
			GROUP BY b.name ORDER BY b.name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var b Board
			if err := rows.Scan(&b.Name, &b.Counts.Ready, &b.Counts.Blocked, &b.Counts.Claimed, &b.Counts.Closed); err != nil {
				return err
			}
			out.Boards = append(out.Boards, b)
		}
		return rows.Err()
	})
	if err != nil {
		return BoardListOutput{}, err
	}
	return out, nil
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
