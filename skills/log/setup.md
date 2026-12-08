# Setting up a client

A client is whoever the work is for. Each has a folder in the store (`$MYNA_HOME`, default `~/myna`) holding its `client.conf` and an `events` folder that myna writes. Run `myna` as described in [SKILL.md](SKILL.md).

## New client

1. Ask the user for a short slug (`acme`) and the client's name. `myna init <slug> --name "<Name>"` creates it; `--example linear` starts from a setup for Linear and GitHub.
2. Tie the folder that holds the client's repos to it: run `myna where --save <slug>` from that folder.
3. Fill in what can be learned rather than asked, and confirm each value with the user before saving it with `myna config set <key> <value>`:
   - `github-org`: the owner in `git remote get-url origin`.
   - `tracker`: `linear`, `jira`, `github` or `none`. With Linear, `linear-workspace` is the slug in any issue URL (`linear.app/<slug>/issue/...`), and `ticket-keys` are the team keys.
   - `ticket-keys` without a tracker: the prefixes in recent branch names and commit subjects.
   - `repo <alias> <name>`: only when the user already has a short name for a repo.
   - `period` and `default` hours: ask. They come from the client's contract.
   - `pr-items`: ask whether the invoice should list a PR once for each day it was worked on (`day`, the default) or once per billing period (`period`: later work and the merge go into its one item).

Done when `myna where` names the client from that folder, and `myna config` shows the values.

## A folder that matches no client, or several

Ask the user which client the work is for, then save the answer with `myna where --save <slug>` from the folder. For one-off work elsewhere, pass `--client <slug>` on each command instead.

## More than one machine

Each machine writes only its own folder under `events/`, so the store can live in a synced folder (iCloud, Dropbox) or a git repo without conflicts. To join a store that wasn't synced, run `myna merge <path to the other store>`; merging twice changes nothing. When `check` says an item was changed on two machines at once, show the user the item and amend it to what they want.

## A log kept as text

`myna import <file> --client <slug>` adds a log written in the layout `myna ls` prints (a date line, two-space projects, four-space items with refs after two spaces). It says whether the result prints back exactly as the file had it. Run `myna check all` afterwards.
