# ai-ticket

Short-lived, shared tickets for coding agents that build one feature together on one machine.

One agent, the Coordinator, splits the feature into Tickets on a Board. The others, the Implementers, each Claim a Ticket, do it and close it, in several processes and git worktrees at once. When the feature is done, the Board can be thrown away.

## What it does

- **Hands out each Ticket once.** When several agents race for one, exactly one gets it.
- **Keeps the order.** A Ticket can have Blockers, and becomes ready when they are all closed. Cycles are refused.
- **Needs no server.** Every process opens the same SQLite file, `ai-ticket.db`, in the repo's shared git directory. All worktrees see it, and it cannot be committed.
- **Works from anywhere:** an MCP server, a CLI and a Go library, with the same operations and rules, on the same Board at the same time.

There is no priority, tag, comment or web page, and it does not work across machines. For a lasting record of your work, use an issue tracker.

## Install

With Go 1.26.4 or later, from a clone of this repo:

```sh
make install      # puts ai-ticket in GOBIN
```

Then add the MCP server to your agent. For Claude Code, run this in the repo where you want to use it, not in the clone:

```sh
claude mcp add ai-ticket -- ai-ticket mcp
```

The server uses the repo it is started in. Outside a git repo, pass a file: `ai-ticket mcp --db path/to/file.db`.

## Run subagents in parallel

The [skill](skills/ai-ticket/SKILL.md) teaches Claude Code to be the Coordinator: it plans the Tickets, asks for your OK, starts one subagent per Ticket in its own worktree, then merges and checks each result before it closes the Ticket. To make it available in all your projects, run this in the clone:

```sh
mkdir -p ~/.claude/skills
ln -s "$PWD/skills/ai-ticket" ~/.claude/skills/ai-ticket
```

Then ask, for example: "Build the login page with parallel subagents, use ai-ticket."

## On the command line

```console
$ ai-ticket board create login-page
login-page: 0 ready, 0 blocked, 0 claimed, 0 closed
$ ai-ticket ticket create --board login-page --title "Add session store"
1 [ready] Add session store
$ ai-ticket ticket create --board login-page --title "Wire form to sessions" --blocked-by 1
2 [blocked] Wire form to sessions (blockers: 1)

$ ai-ticket ticket claim --board login-page --agent impl-1
counts: 0 ready, 1 blocked, 1 claimed, 0 closed
1 [claimed by impl-1] Add session store
board: login-page
$ ai-ticket ticket close 1 --agent impl-1 --resolution "done in abc123"
1 [closed] Add session store
now ready:
2 [ready] Wire form to sessions (blockers: 1)
```

`--body -` reads a Ticket's body from stdin, and `--json` prints what the MCP tool returns. `ai-ticket --help` lists every command, and `ai-ticket <command> --help` shows its flags.

Each command is also an MCP tool: `ai-ticket ticket claim` is `ticket_claim`, and `--blocked-by` is the field `blocked_by`.

## Good to know

- An agent holds at most one Claim per Board, so give each agent its own name. Names are trusted, not checked.
- Claims never expire. If an agent dies, any other can `ticket release` its Ticket.
- Closing is final: a closed Ticket cannot be edited or reopened.
- Deleting a Board is permanent. Agents are told to ask you first, but nothing enforces it.

## As a Go library

```go
path, err := ticket.DefaultPath() // the file shared by all worktrees of this repo
if err != nil {
	return err
}

store, err := ticket.Open(path)
if err != nil {
	return err
}
defer store.Close()

out, err := store.TicketClaim(ctx, ticket.ClaimInput{Board: "login-page", Agent: "impl-1"})
```

The package is `github.com/henomis/ai-ticket`. To add the tools to an MCP server of your own, call `mcpserver.Register(server, store)`.

## Documentation

- [Specification](docs/SPEC.md): every rule and operation
- [Glossary](GLOSSARY.md)
- [Why a shared SQLite file and no daemon](docs/adr/0001-shared-sqlite-file-no-daemon.md)
- [License](LICENSE): Apache 2.0

## Develop

```sh
make build      # build ./ai-ticket
make check      # formatting, vet and tests: run it before a commit
make lint       # golangci-lint
make help       # every target
```
