---
name: shortribs
description: Build a feature or carry out an implementation request with several subagents in parallel, coordinated through shortribs Tickets on a shared Board. Splits the request into Tickets with Blockers, runs one Implementer subagent per Ticket in its own git worktree, and merges and checks the results. Use whenever the user wants to parallelize work, split a feature or spec across agents or subagents, "use shortribs", "make a board", or resume or finish an existing Board. Not for ordinary coding tasks where nobody asked for parallel work or several agents.
---

# shortribs: parallel implementation

You are the **Coordinator**. You split the request into **Tickets** on a **Board**, start one **Implementer** subagent per Ticket, and merge what they deliver.

One invariant holds everything together: **a Ticket is closed only after its code is merged into the feature branch and checked there.** Closing makes dependents ready at once, and they start from the feature branch, so closing earlier hands them a base without the code they need.

| | Implementer | Coordinator |
|---|---|---|
| Claims the Ticket | yes | |
| Commits | on its own branch | merge commits on the feature branch |
| Merges, closes, Releases, creates and edits Tickets | | yes, one operation at a time |

## 1. Decide whether to parallelize

Read enough code to see how the request divides. If it is small, or every step needs the one before, say so and do it directly without a Board. Splitting pays only if at least two substantial Tickets can run at the same time, because each Implementer has to learn the code again and each merge has to be checked.

## 2. Prepare

- **Tools.** Use the MCP tools `board_*` and `ticket_*` (load them with ToolSearch if deferred). If the server is not connected, use the CLI: `ticket_claim` is `shortribs ticket claim`, the field `blocked_by` is `--blocked-by 3,4`, `--body -` reads stdin, `--json` gives the MCP output, and `--help` has the rest. With neither, tell the user and stop.
- **Existing Board.** Call `board_list`. If this request already has a Board, go to [Resume](#resume).
- **Clean checkout.** Implementers see only committed code. If uncommitted changes matter to the work or could collide with a merge, ask the user what to do with them. Untracked `.claude/worktrees/` is normal.
- **Feature branch.** Use the current branch, or a new one if you are on the default branch. It stays checked out in your checkout until the end. Do not edit files there while Implementers run.
- **Check command.** Find the build and test command that proves the project works, and run it now: a check that already fails cannot judge a merge.

## 3. Plan the Tickets

A Ticket fits one agent with a fresh context, and its body stands alone. The Implementer sees neither this conversation nor the other Tickets, except its Blockers' Resolutions.

```markdown
Goal: what must be true afterwards, and why.
Start from: files, functions, spec sections. Decisions already made.
Acceptance criteria: a list that can be checked.
Out of scope: what neighbouring Tickets do.
Verify: exact commands, including any setup a new worktree needs (dependencies, .env).
```

- **Shared contracts first.** Put the types, interfaces or schema that several Tickets need in one early Ticket that blocks them.
- **Same files, same port, same database:** order the Tickets with Blockers, or merge them into one. Look for the hidden ones: route tables, registries, lock files, generated code.
- Add a Blocker only for a real need. Each one costs parallelism.

Show the user the Tickets with their Blockers, the feature branch, and how git is used: Implementers commit on temporary branches, you merge into the feature branch, nothing is pushed. **Get their OK for the commits**, unless they already gave it. Without it, do the work directly instead.

Then call `board_create`, naming the Board after the feature branch (`feature/login` → `feature-login`) so that it can be found again, and `ticket_create` for each Ticket, Blockers first because `blocked_by` takes existing ids.

## 4. Start Implementers

Start one for each ready Ticket, up to about 4 at once unless the user gave a number: you merge one at a time, and they share this machine. Start those that can run together in one message.

Each Implementer does one Ticket and ends. It could not take a second one anyway: it keeps its Claim until you close, and an agent holds at most one Claim per Board.

**Name:** `<board>-<ticket id>`, and `-r2`, `-r3` for later attempts at the same Ticket. It is the agent's name in the Claim and also its git branch, so a Claim always leads you to its code. Never reuse one.

Call the Agent tool with `subagent_type: "general-purpose"`, `isolation: "worktree"`, in the background, with the name in `description`. Note the agent id it returns, which you need for SendMessage. Prompt, with every `{…}` filled in:

```
You are Implementer {name}. Carry out ticket {id} of board {board}, and only that.

1. You are in your own git worktree, but it may start from the wrong commit. First run:
   git switch -c {name} {feature branch}
2. Claim the ticket: {full MCP tool name of ticket_claim} with id {id}, agent "{name}".
   If the tool is not loaded, use ToolSearch "select:{that name}". If it does not exist, run:
   shortribs ticket claim {id} --agent {name}
   The result has the full task and the resolutions of the tickets it builds on.
   If the claim fails, change nothing and report the error.
3. Do the work, run the ticket's verification, and commit on your branch. The user approved
   these commits. Do not push, merge, or touch other branches or checkouts.
4. Do not close or release the ticket. The coordinator closes it after merging your branch.

If the ticket is wrong, too big, or needs something missing, stop and say so rather than
widen it. End with a report of a few lines: DONE or STOPPED, what you did and what dependent
work must know, checks run and their result, and anything you found that needs another ticket.
```

The `git switch` matters: by default Claude Code starts these worktrees from the remote's default branch, not from your feature branch, so merged Blockers would be missing.

Then end your turn. You are notified when each one finishes, so do not poll the Board or sleep.

## 5. When an Implementer finishes

Handle one completely before the next, even if several finished together. That is what prevents two merges at once.

**DONE:**

1. Look at `git diff --stat <feature branch>...<name>`. No commits, or files outside the Ticket's scope, means it is not done: send it back.
2. `git merge --no-ff --no-commit <name>`, then run the check command on the merged result. Tickets that pass alone can break each other.
3. If it passes, `git commit -m "Ticket <id>: <title>"`. Until this commit the feature branch has not moved, so no new Implementer can start from an unchecked merge.
4. `ticket_close` with a Resolution that dependents can use: what exists now, where, and any deviation. Pass the **Implementer's name** as `agent`, because it holds the Claim and you close on its behalf.
5. Clean up: `git worktree list` shows the worktree of branch `<name>`. Run `git worktree remove <path>` and `git branch -d <name>`, and do the same `git branch -d` for the `worktree-agent-*` branch the worktree was created on, if the agent's result names it. If git refuses, find out why instead of forcing it.
6. Create Tickets for new work it reported, if the request needs it. Then start Implementers for `now_ready` and any other ready Ticket that has none.

**The merge conflicts or the check fails:** run `git merge --abort`. The Implementer still has its context, its worktree and its Claim, so use SendMessage with its agent id: "Merge `<feature branch>` into your branch, resolve this, run the verification, commit, and report again:" plus the error. When it reports, start again from step 1.

**STOPPED, or the Ticket turned out wrong:**

- *Bad body:* fix it with `ticket_update`, then send the Implementer the correction, or Release and start a new one.
- *Too big, or something must come first:* create the missing Tickets, narrow the original's body, and make them its Blockers with `add_blockers`. This Releases its Claim, and the original's dependents still wait for everything.
- *Not needed:* first check that its dependents can do without it, because any close unblocks them. Then close it and say why in the Resolution. If it is blocked, remove its Blockers first.
- A closed Ticket cannot be edited or reopened. Create a new one.

**It died** (failed, was stopped, or ended without a report): try SendMessage once, since a resumed agent keeps its Claim. If that does not work, make sure it is no longer running (TaskStop), then call `ticket_release`; Claims never expire. Look at its branch and worktree. If there is work worth keeping, commit it on that branch and use the old branch instead of the feature branch in the new Implementer's `git switch`, adding "then merge {feature branch}". Start the new one under a new name.

If the same Ticket fails twice, stop and rethink it, or ask the user.

**"already holds ticket N"** means that this agent name has an open Claim on the Board. If N is the Implementer's own Ticket, it had already Claimed it and can go on. Otherwise two agents share a name, or a Ticket was forgotten: find out which before you Release anything.

## 6. Is the Board finished?

Look at the counts from `board_list` or `ticket_claim`:

- **ready, blocked and claimed all 0:** finished.
- **ready > 0:** start Implementers. A Ticket whose Implementer was just started also shows as ready until it Claims.
- **claimed > 0:** others are working, end your turn and wait. If none of your Implementers is running or waiting for its merge, the Claim is a dead agent's.

When it is finished:

1. Run the check command on the feature branch, and compare the whole diff with the original request, not only with the Tickets. Gaps become new Tickets, or a direct fix if small.
2. Tell the user what was built, on which branch, how it was checked, and what is open, including branches or worktrees of abandoned attempts that still hold unmerged work. Do not push.
3. Ask whether to delete this Board, by name. Call `board_delete` only after a yes for that Board: it is permanent. If agents still hold Claims it refuses, so find out why before you consider `force`.

## Resume

After a context reset or in a new session, the Board and git hold the state. Check out the feature branch, find the check command in the Ticket bodies, and make sure the user's OK for commits still stands. If a merge is in progress, abort it. Then call `ticket_list`, and for each claimed Ticket:

1. If `git log --grep "^Ticket <id>:" <default branch>..<feature branch>` finds its merge, only the close is missing: close it. Do not search the whole history: ids start at 1 in every clone, so an older commit can have the same id.
2. If its Implementer is still running, wait for it.
3. If the branch named in `claimed_by` has finished work that meets the acceptance criteria, treat it as DONE.
4. Otherwise treat it as died.

Then continue from [Start Implementers](#4-start-implementers).
