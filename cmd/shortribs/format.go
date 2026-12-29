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
	"fmt"
	"strings"

	ticket "github.com/henomis/shortribs"
)

// format returns the short text for the Output of an operation.
func format(out any) string {
	switch out := out.(type) {
	case ticket.Counts:
		return fmt.Sprintf("%d ready, %d blocked, %d claimed, %d closed\n", out.Ready, out.Blocked, out.Claimed, out.Closed)
	case ticket.Board:
		return out.Name + ": " + format(out.Counts)
	case ticket.BoardListOutput:
		return list(out.Boards, "no boards\n")
	case ticket.BoardDeleteOutput:
		return "deleted " + out.Name + "\n"
	case ticket.Ticket:
		s := fmt.Sprintf("%d [%s", out.ID, out.State)
		if out.ClaimedBy != "" {
			s += " by " + oneLine(out.ClaimedBy)
		}

		s += "] " + oneLine(out.Title)
		if len(out.BlockedBy) > 0 {
			s += " (blockers: " + strings.Trim(fmt.Sprint(out.BlockedBy), "[]") + ")"
		}

		return s + "\n"
	case ticket.ListOutput:
		return list(out.Tickets, "no tickets\n")
	case ticket.FullTicket:
		s := format(out.Ticket) + "board: " + out.Board + "\n"
		for _, b := range out.Blockers {
			s += fmt.Sprintf("blocker %d [%s] %s", b.ID, b.State, oneLine(b.Title))
			if b.Resolution != "" {
				s += ": " + oneLine(b.Resolution)
			}

			s += "\n"
		}

		if out.Resolution != "" {
			s += "resolution: " + out.Resolution + "\n"
		}

		if out.Body != "" {
			s += "\n" + strings.TrimSuffix(out.Body, "\n") + "\n"
		}

		return s
	case ticket.ClaimOutput:
		if out.Ticket == nil {
			return "no ticket is ready\ncounts: " + format(out.Counts)
		}

		return "counts: " + format(out.Counts) + format(*out.Ticket)
	case ticket.CloseOutput:
		return format(out.Ticket) + "now ready:\n" + list(out.NowReady, "no tickets\n")
	}

	panic(fmt.Sprintf("no text format for %T", out))
}

// oneLine keeps a value from looking like another line of the output.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func list[T any](items []T, empty string) string {
	if len(items) == 0 {
		return empty
	}

	var s strings.Builder
	for _, item := range items {
		s.WriteString(format(item))
	}

	return s.String()
}
