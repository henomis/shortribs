# shortribs

Short-lived tickets that coding agents share while they build one feature together on one machine.

You, an agent or a script puts the work on a Board. Each agent Claims a Ticket, does it and closes it, in as many processes and git worktrees as you like. When the feature is done, the Board can be thrown away.

## Why the name?

The idea came to me while I was preparing short ribs for dinner. I wrote a [spec](docs/SPEC.md), and some agents built the project from it.

## What it does

- **Gives a Ticket to one agent at a time.** When several agents race for one, exactly one gets it.
- **Keeps the order.** A Ticket can have Blockers, and becomes ready when they are all closed. Cycles are refused.
- **Needs no server.** Every process opens the same SQLite file, `shortribs.db`, in the repo's shared git directory. All worktrees see it, and it cannot be committed.
- **Works from anywhere:** an MCP server, a CLI and a Go library, with the same operations and rules, on the same Board at the same time.

There is no priority, tag or comment, and it does not work across machines. For a lasting record of your work, use an issue tracker.

## Install

```sh
curl -fsSL https://simonevellei.com/shortribs/install.sh | sh
```

The [script](web/install.sh) downloads the latest [release](https://github.com/henomis/shortribs/releases) for Linux or macOS, checks it against the checksums of the release and puts `shortribs` in `~/.local/bin`. With Go 1.26.4 or later, you can also run `make install` in a clone of this repo.

Then add the MCP server to your agent. For Claude Code, run this in the repo where you want to use it, not in the clone:

```sh
claude mcp add shortribs -- shortribs mcp
```

The server uses the repo it is started in. Outside a git repo, pass a file: `shortribs mcp --db path/to/file.db`.

## Ways to use it

There are no roles: anyone can create, Claim and close Tickets, and you decide who does what.

- **You plan, agents work.** Write the Tickets [on the command line](#on-the-command-line), then tell each agent: "Claim the next ticket on the shortribs board login-page, do it and close it. Repeat until none is ready."
- **An agent plans, others work.** Ask one agent: "Split the login page into tickets on a shortribs board, then have three subagents claim and close them, each in its own worktree."
- **A script runs the agents.** A loop Claims a Ticket, gives it to an agent and closes it: see the [example](https://simonevellei.com/shortribs/docs.html#script).

You can take a Ticket too: Claim it with your own name as `--agent`.

## On the command line

```console
$ shortribs board create login-page
login-page: 0 ready, 0 blocked, 0 claimed, 0 closed
$ shortribs ticket create --board login-page --title "Add session store"
1 [ready] Add session store
$ shortribs ticket create --board login-page --title "Wire form to sessions" --blocked-by 1
2 [blocked] Wire form to sessions (blockers: 1)

$ shortribs ticket claim --board login-page --agent impl-1
counts: 0 ready, 1 blocked, 1 claimed, 0 closed
1 [claimed by impl-1] Add session store
board: login-page
$ shortribs ticket close 1 --agent impl-1 --resolution "done in abc123"
1 [closed] Add session store
now ready:
2 [ready] Wire form to sessions (blockers: 1)
```

`--body -` reads a Ticket's body from stdin, and `--json` prints what the MCP tool returns. `shortribs --help` lists every command, and `shortribs <command> --help` shows its flags.

Each board and ticket command is also an MCP tool: `shortribs ticket claim` is `ticket_claim`, and `--blocked-by` is the field `blocked_by`.

## In the browser

```console
$ shortribs web
http://127.0.0.1:4680  (Ctrl-C to stop)
```

Open the address to see the Boards and their Tickets, with the bodies as formatted markdown. The pages are read-only and update themselves while you look. Only this machine can open them, unless you use `--host 0.0.0.0`: then anyone who can reach your machine can read them, with no login. Use `--port` for another port.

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

The package is `github.com/henomis/shortribs`. To add the tools to an MCP server of your own, call `mcpserver.Register(server, store)`.

## Documentation

- [Guide](https://simonevellei.com/shortribs/docs.html): how to use it, with examples
- [Specification](docs/SPEC.md): every rule and operation
- [Glossary](GLOSSARY.md)
- [Why a shared SQLite file and no daemon](docs/adr/0001-shared-sqlite-file-no-daemon.md)
- [Security](SECURITY.md): what it does not protect against, and how to report a problem
- [License](LICENSE): Apache 2.0

## Develop

```sh
make build      # build ./shortribs
make check      # formatting, vet and tests: run it before a commit
make lint       # golangci-lint
make help       # every target
```
