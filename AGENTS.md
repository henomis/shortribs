# AGENTS.md

Rules for any coding agent that works on shortribs. Read them before you change it. [docs/SPEC.md](docs/SPEC.md) has every rule of the product, and [GLOSSARY.md](GLOSSARY.md) the words to use.

## What shortribs is

- A short-lived board that coding agents share while they build one feature on one machine. It is not an issue tracker. Section 7 of the spec lists what is out of scope: do not add any of it unless the maintainer asks.
- It has no roles. A person, an agent or a script can do any operation. Do not write code or docs that assume one way to use it.
- It has no daemon. Every process opens the SQLite file itself. [ADR 0001](docs/adr/0001-shared-sqlite-file-no-daemon.md) says why.

## Code

- All rules live in the library, `package ticket`. The MCP server, the CLI and the web pages are thin layers with no rules of their own. The web pages are read-only.
- The library must not import the MCP SDK.
- A check and the change that depends on it go in one write transaction.
- Every MCP tool has a CLI command with the same name and fields. A test checks it.
- Pass values to SQL as parameters. Put together only constant SQL.
- Mark a known limit of a simple solution with a comment: `shortcut: <the limit>, <when to upgrade>`.
- Every `.go` file carries the Apache license header. `make license` adds it.

## Tests

- A rule about several agents at once needs a test with several OS processes, not only goroutines.
- Run `make check` and `make lint` before a commit.

## User-facing text

- Write plain, short English sentences that say what the user sees and does.
- When an operation or a rule changes, change the spec, the command help, the MCP tool description and `web/docs.html` together. Change the README only when the pitch, the install or its examples change.
- Command output in the README and on the website is real output. Run the command again when its format changes.
