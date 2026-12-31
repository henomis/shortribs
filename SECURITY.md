# Security

## Report a vulnerability

Do not open a public issue for a security problem. Use GitHub's private report instead: on the [Security tab](https://github.com/henomis/shortribs/security) of the repository, choose **Report a vulnerability**. Only the maintainer sees it.

Say what you found, the version of shortribs (`shortribs --version`), your system, and the steps that show it. The fix is released first, then the report is made public, with credit to you unless you ask otherwise.

## Supported versions

Only the latest release gets security fixes. Running the install script again updates shortribs.

## Check a download

Each release file carries a build attestation: it shows the file was built by this repository's release workflow, from the tag of that release. To check one you downloaded, run:

```sh
gh attestation verify shortribs_Linux_x86_64.tar.gz --repo henomis/shortribs
```

## What shortribs does not protect against

shortribs keeps agents that work together from taking the same Ticket. It is not a barrier between agents that do not trust each other.

- **Agent names are trusted.** An agent is who it says it is, and can close a Ticket in the name of another.
- **Every agent can do everything.** Any agent can edit or Release any open Ticket, and delete a Board. Agents are told to ask you before they delete one, but nothing enforces it.
- **A Ticket is text that agents act on.** The title, body and Resolution that one agent writes are read by others. Do not put text you do not trust in a Ticket, or secrets.
- **The database is a plain file.** `shortribs.db` is not encrypted. Anything that can read or write your repo's git directory can read or change it.
- **`shortribs web` has no login.** While it runs, any program or user on this machine that can reach its port can read all the Tickets of the repo, even if they cannot read the file. They cannot change them there. Other machines cannot connect to it, unless you use `--host`: then anyone who can reach that address can read the Tickets and the path of the database file, over a connection that is not encrypted. Use it only on a network you trust.
