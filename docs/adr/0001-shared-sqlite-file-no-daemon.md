# Agents share a SQLite file, not a server

Several agent processes must see the same live tickets, and exactly one may win a claim. Each process runs its own stdio MCP server (or uses the Go library directly) and opens the same SQLite file in the repo's shared git directory, so SQLite transactions provide the atomicity and there is no daemon to start, monitor or restart.

## Considered Options

- **One long-running HTTP server**: rejected because someone has to manage its lifecycle.
- **Markdown files (`tk`)**: rejected after testing: 8 agents racing for one ticket were all told they had it, and 9 of 10 concurrent dependency edits were lost.

## Consequences

- All agents must be on one machine. Supporting several would need a different design.
- The file lives in the git common directory, so every worktree finds it and it cannot be committed.
- `shortribs web` is an HTTP server, but only for a person who wants to look. It opens the same file, and no agent depends on it.
