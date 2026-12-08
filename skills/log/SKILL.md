---
name: log
description: Logging finished work in myna. Use to log work, reword or fix an item, set a day's hours, or set up a client.
---

# Log

The log backs the user's invoices and status reports, so each item is an **invoice line**: one piece of work a client's manager would recognise, said in a phrase. The `myna` command reads and writes it. Wherever this skill says `myna`, run the command: in Claude Code, `"${CLAUDE_PLUGIN_ROOT}/bin/myna"`; in another agent, `myna` from your PATH.

`myna where` names the client this folder belongs to, and shows how a bare `#123` will be written here. If it says no client matches, or the user wants a new client, follow [setup.md](setup.md).

## Log a piece of work

1. **Find the ticket.** Take the key from the branch name (`jane/abc-123-fix-totals` → `ABC-123`), else from the commits or the PR title. No ticket is fine.
2. **Pick the project.**
   - Reviews and meetings fill their project in themselves (`fallback` in `client.conf`), so leave `-p` off.
   - A ticket used before: `myna projects --ref ABC-123` prints the project it went under. Use that.
   - A new ticket, when `myna config get tracker` isn't `none`: the ticket's project in the tracker, spelled exactly as the tracker has it. The "Project for an item" part of `myna sources show <tracker>` says how to look it up.
   - Otherwise, reuse a name from `myna projects`. Coin a new one only when none fits.
3. **Write the item** by the rules below.
4. **Add it**: `myna add "<what>" <refs...> -p "<project>"`. A bare `#123` gets this repo's name.
   - If `add` says that day already has an item for the PR, fold the new work into that item with the `amend` command it prints, rewording the whole item.
   - If `add` says the PR already has an item this billing period (clients with `pr-items = period` keep one item per PR per period), do the same. If the new work is different work, such as a rework after review or a new problem, add it again with `--tag followup` instead.
   - If `add` refuses for another reason, it names the rule and writes nothing. Fix the item and add it again.
5. **Tell the user** in one line what you logged.

Done when `myna add` or `myna amend` printed the item.

## Writing the item

Start with a past-tense verb that says what happened. The verb sets the item's **kind**, which decides what refs it needs and how reports group it. `myna kinds` lists the verbs:

- **shipped** (merged, released, deployed): your PR landed that day. Needs the PR.
- **built** (built, fixed, implemented, refactored, designed): work on a PR or ticket that hasn't landed. When it merges on a later day, that day gets its own **merged** item. If `add` says the PR already has an item this billing period, say so in that item instead: `myna amend <id> "fixed and merged ..."`. It stays on its day.
- **reviewed** (reviewed, approved, tested): someone else's PR. Needs the PR.
- **researched** (investigated, researched, evaluated): research that reached a conclusion.
- **wrote** (wrote, drafted, documented, specified): a doc. Link it.
- **planned** (filed, planned, scoped, triaged): tickets. Needs the ticket.
- **met** (met, ran, presented, interviewed, paired): a meeting, written as `met for weekly planning, 2h`.
- **supported** (supported, handled, resolved): support or incident work.

Combine verbs when one item covers both ("filed and built ..."). The most significant one sets the kind.

One item per PR or ticket per day, or per billing period for a PR when the client has `pr-items = period`. Testing, QA evidence, risk assessment and review fixes belong in that item ("..., with QA evidence"). Describe the outcome in plain words a client can read: what changed for them, with secrets, customer data and internal URLs left out.

**Refs** go after the text as separate arguments: `ABC-123` for a ticket, `#45` or `repo#45` for a PR, a short link such as `notion:<id>` when `client.conf` has a `link notion` rule, or a URL on one of the client's systems.

```
myna add "merged order totals that include shipping, with QA evidence" ABC-123 #45 -p "Storefront - Checkout"
myna add "reviewed the date picker timezone fix" ABC-118 web#49
myna add "wrote the order totals spec" ABC-140 notion:Order-totals-spec-1a2b -p "Storefront - Checkout"
myna add "met for weekly planning, 2h"
```

## Fix an item

Every change goes through a command: the files under `events/` are append-only, and myna writes them. Name the item by its id (`myna last` and `myna ls --style short` show ids), or by a ref on its day (`-d <date>`, default today):

- Reword it: `myna amend <id> "<the whole item, reworded>" [new refs...]`. Refs it had are kept. To drop a wrong ref, give the full set with `--clear refs`.
- Move it to another project: `myna amend <id> -p "<project>"`. To another day: `myna amend <id> --move <date>`. It keeps its id and history.
- Give it its own hours: `myna amend <id> -h 2h`. Take them away: `myna amend <id> --clear hours`.
- Mark it as different work from the PR's other items in the period: `myna amend <id> --tag followup`.
- Remove it: `myna remove <id>`.
- See what happened to it: `myna history <id>`.

## Hours

Hours belong to the day. The first item of a weekday gives it the client's `default` hours. When the user states different hours for a day (a half day, say), set them with `myna hours <date> <h>`. Put `-h <h>` on an item only when the user gave hours for that piece of work. To take a split day (hours on every item) back to flat, `myna hours <date> <h> --flat` clears the items' hours in the same write. When work lands on a weekend, `add` says so: ask the user whether that day bills, then set it with `myna hours <date> <h>`, using `0h` to leave it unbilled.
