# shortribs

Short-lived, shared work tracking for a group of coding agents building one feature together on one machine.

## Language

### Agents

**Coordinator**:
The agent that breaks a feature into **Tickets** and starts the **Implementers**.
_Avoid_: Planner, lead, orchestrator

**Implementer**:
An agent started by the **Coordinator** to carry out **Tickets**.
_Avoid_: Worker, sub-agent

### Work

**Board**:
The set of **Tickets** for one feature, created by the **Coordinator** and deleted as a whole, only with a human's approval. A repo can have several Boards at once.
_Avoid_: Project, epic, feature, workspace

**Ticket**:
A unit of work on a **Board** that one **Implementer** can carry out. It is temporary and is not a record of the project's history.
_Avoid_: Issue, task, card

**Claim**:
The exclusive hold one agent has on a **Ticket** while working on it. A **Ticket** has at most one **Claim**, and an agent has at most one per **Board**.
_Avoid_: Assignment, lock, start

**Release**:
Giving up a **Claim** without closing the **Ticket**, by its holder or by any other agent when the holder has died.
_Avoid_: Unassign, unlock, expire

**Resolution**:
The short note, required when a **Ticket** is closed, that says what was done or why nothing was needed.
_Avoid_: Cancelled, outcome, close reason

**Blocker**:
A **Ticket** that must be closed before another **Ticket** can be **Claimed**. Blockers form a graph that never contains a cycle.
_Avoid_: Dependency, parent, prerequisite

**Ready**:
Said of a **Ticket** that is open, has no **Claim**, and whose **Blockers** are all closed.
_Avoid_: Available, unblocked
