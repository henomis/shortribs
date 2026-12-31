# shortribs specification

Short-lived, shared tickets for coding agents working on one feature, on one machine, in several processes and git worktrees. Terms are defined in [GLOSSARY.md](../GLOSSARY.md). The storage decision is explained in [ADR 0001](adr/0001-shared-sqlite-file-no-daemon.md).

## 1. Structure

Module `github.com/henomis/shortribs`:

| Package | Role |
|---|---|
| root, `package ticket` | The library. Holds all rules. `Open(path)` returns a `Store` with one method per operation, each shaped `func(ctx, Input) (Output, error)` |
| `mcpserver` | Registers every operation as a tool on a given MCP server, so it can be embedded in another one |
| `webui` | Read-only web pages that show the Boards and Tickets. `Handler(store)` returns an `http.Handler` |
| `cmd/shortribs` | The CLI. Parses flags into the same Input structs. `shortribs mcp` serves MCP over stdio, `shortribs web` serves the web pages |

- MCP, CLI and web pages are thin layers with no rules of their own. All can be used on the same Board at the same time.
- Importing only the library must not pull in the MCP SDK or goldmark.
- Dependencies: `modernc.org/sqlite` (no C compiler needed), the official `github.com/modelcontextprotocol/go-sdk`, and `github.com/yuin/goldmark` to format markdown on the web pages. The CLI uses the standard `flag` package.

## 2. Storage

- One SQLite file per repo, `shortribs.db`, in the directory given by `git rev-parse --git-common-dir`. All worktrees share it, and it cannot be committed.
- The path can be overridden: `Open(path)` in the library, `--db` in the CLI, also in `shortribs mcp` and `shortribs web`. Outside a git repo the override is required.
- No daemon. Every process opens the file itself. `shortribs web` is one more such process, and no operation needs it.
- Every operation is atomic across processes: a check and the change that depends on it happen in one write transaction. Use immediate transactions and a busy timeout.

## 3. Data

**Board**: a name. A repo can have several.
- Names use lowercase letters, digits, `.`, `_` and `-`, and start with a letter or digit. Creating a name that exists is an error.

**Ticket**: `id`, `title`, `body` (markdown, including acceptance criteria), Blockers, Claim holder, Resolution, created/updated/closed timestamps.
- Ids are integers, unique across all Boards in the repo. They are never reused, even after a Board is deleted, so a leftover agent cannot act on an unrelated new Ticket.
- `title` is required.
- There is no priority, type, tag or comment.

**Ticket state** is derived, never stored:

| State | Meaning |
|---|---|
| `closed` | Has been closed |
| `claimed` | Open, with a Claim |
| `blocked` | Open, no Claim, at least one Blocker is open |
| `ready` | Open, no Claim, all Blockers closed |

## 4. Rules

### Claim
1. A Ticket has at most one Claim. When several agents race for it, exactly one wins.
2. Only a `ready` Ticket can be Claimed.
3. With an id, that Ticket is Claimed or the call fails. Without one, the oldest `ready` Ticket of the given Board is Claimed.
4. If no Ticket is `ready`, the result is normal, not an error: no Ticket, plus the Board's counts. The caller can then tell a finished Board (nothing ready, blocked or claimed) from one where others are still working. There is no call that waits.
5. The agent passes its own name. It is trusted, not authenticated.
6. An agent holds at most one Claim per Board. A second Claim is refused, and the error names the Ticket already held. This exposes forgotten Tickets and two agents sharing a name.

### Release
7. Any agent can Release any Claim. Claims never expire on their own.

### Blockers
8. Adding a Blocker that would create a cycle is refused, including a Ticket blocking itself.
9. Adding an open Blocker to a claimed Ticket Releases its Claim in the same transaction. So a claimed Ticket never has open Blockers.
10. A Blocker must be on the same Board.

### Close
11. A Resolution is required.
12. Closing a Ticket claimed by another agent is refused.
13. Closing a `blocked` Ticket is refused, and the error names its open Blockers. If the Ticket is not needed, remove its Blockers first.
14. Any agent can close a `ready` Ticket without a Claim: the work is not needed, or its Claim was Released too early and the work is done.
15. Any close unblocks dependents, whatever the Resolution says. There is no cancelled state.
16. The result lists the Tickets that this close made `ready`.
17. Closing is final. There is no reopen, and a closed Ticket cannot be edited: file a new one.

### Board lifetime
18. A Board exists until it is explicitly deleted. There is no TTL and no automatic deletion.
19. An agent must ask a human, and get a yes for that Board, before deleting it. The `board_delete` tool description and the CLI help say so. Like agent names, this is trusted, not enforced.
20. Deleting is refused while the Board has Claims, and the error lists them, unless `force` is given.
21. Deletion is permanent and removes all the Board's Tickets.

### Roles
22. There are none. Any agent can perform any operation; prompts decide who does what. The only exception is the human's yes in rule 19.

## 5. Operations

Same names and fields in MCP and CLI: the tool `ticket_claim` is the command `shortribs ticket claim`, and the field `blocked_by` is the flag `--blocked-by`. Fields in **bold** are required.

| MCP tool | Input | Output |
|---|---|---|
| `board_create` | **name** | Board |
| `board_list` | | Boards with counts per state |
| `board_delete` | **name**, force | Deleted name |
| `ticket_create` | **board**, **title**, body, blocked_by | Ticket |
| `ticket_update` | **id**, title, body, add_blockers, remove_blockers | Ticket |
| `ticket_list` | **board**, state | Tickets |
| `ticket_get` | **id** | Full Ticket |
| `ticket_claim` | id or board, **agent** | Full Ticket or none, plus counts |
| `ticket_release` | **id** | Ticket |
| `ticket_close` | **id**, **agent**, **resolution** | Ticket, plus Tickets now ready |

A full Ticket has the body and its Blockers' Resolutions. No other output has a body, so that whoever creates the Tickets does not get back the long text they wrote.

The Board is always passed explicitly. There is no "current board".

### CLI

```
shortribs board create login-page
shortribs ticket create --board login-page --title "Add form" --blocked-by 3,4 --body -
shortribs ticket claim --board login-page --agent impl-1
shortribs ticket close 5 --agent impl-1 --resolution "done in abc123"
shortribs mcp
shortribs web
```

- The Board name in `board create|delete` and the Ticket id are positional. Flags may come before or after them.
- `--body -` reads the body from stdin.
- Output is short text, or with `--json` the same structure MCP returns. `mcp` and `web` are not operations: they have no `--json` and no MCP tool.
- Errors go to stderr with a non-zero exit code.
- `shortribs --version` prints the version. The MCP server gives the same one to its clients.

### Web pages

`shortribs web` shows the Boards and Tickets to a person in a browser. It runs in the foreground, only while someone wants to look, until Ctrl-C.

| Page | Shows |
|---|---|
| `/` | All Boards, with counts per state and progress |
| `/boards/<name>` | The Board's Tickets, oldest first. `?state=ready` shows only one state |
| `/tickets/<id>` | The full Ticket, and the Tickets it blocks |

- Each of these pages shows the absolute path of the database file, to tell which repo its Boards belong to.
- The pages are read-only: a request that is not GET or HEAD is refused.
- It listens on 127.0.0.1, or on the IP address given with `--host`. `--host 0.0.0.0` listens on every address of the machine, IPv6 too, so other machines can read the pages. A name or an empty value is refused.
- It uses port 4680 or the one given with `--port`. `--port 0` takes any free port. If it cannot open the port, it exits with an error that suggests `--port` or `--host`.
- It prints the address when the port is open. It does not open a browser.
- A request whose Host is a name other than `localhost`, not an IP address, is refused, so that another website cannot read the pages through the browser.
- There is no login: any program or user on the machine can read the pages, and with `--host` anyone who can reach the address. The connection is not encrypted.
- Bodies and Resolutions are formatted markdown. They are not trusted: HTML in them is shown as text, and links that would run a script do not work.
- The pages load nothing from other hosts, including images in a body.
- An open page updates itself about every 5 seconds while it is visible. If it cannot, it keeps its content and says that it is not up to date. Without JavaScript the pages work, but do not update themselves.

## 6. Acceptance criteria

1. Several OS processes race to Claim one Ticket: exactly one succeeds.
2. Several OS processes add different Blockers to one Ticket at once: none is lost.
3. Several OS processes, each with its own agent name, repeatedly Claim the next `ready` Ticket and close it until none is left: every Ticket is handed out exactly once.
4. Direct and indirect cycles are refused and leave the graph unchanged.
5. Adding an open Blocker to a claimed Ticket Releases it, and closing that Blocker makes it `ready` again.
6. Closing returns exactly the Tickets that became `ready`, not those with other open Blockers.
7. Closing another agent's Ticket, a `blocked` Ticket, or any Ticket without a Resolution is refused.
8. An agent holding a Claim cannot get a second one on the same Board, with or without an id, but can on another Board.
9. Deleting a Board with Claims is refused without `force`.
10. Ids of a deleted Board are not reused.
11. Two worktrees of one repo see the same Tickets, and `git status` stays clean.
12. Every MCP tool has a matching CLI command with matching fields, checked by a test.
13. The library package does not depend on the MCP SDK.
14. `shortribs web` shows a Ticket that another process creates after it started, and Ctrl-C stops it with exit code 0.
15. The web pages refuse every method except GET and HEAD, and every Host that is a name other than `localhost`.
16. HTML and script links in a Ticket do not reach a web page as working HTML.

## 7. Out of scope

Several machines, authentication, priority, tags, comments, reopening, automatic expiry of Claims or Boards, a waiting call, a web page that changes anything, a terminal UI, shell completion, config files, an agent-name environment variable.
