# myna: file format and product spec

Status: draft. The format can still change before 1.0.

myna keeps a log of finished work, one item per piece of work, written as the work finishes (usually by a coding agent). The same log becomes an itemised invoice attachment, a standup, a weekly update or a performance-review brag doc. It records **what** was done, not how long it took: hours are a flat day rate unless you say otherwise.

The log is written by tools, not by hand. Agents and people use the `myna` command, which checks every change before it writes. The files are still plain text, one JSON object per line, so any agent can read them and any tool can be written for them.

The format part (sections 1–4) is public domain (CC0), so anyone can write tools for it.

---

## 1. The store

All logs live in one folder you own, the **store**: `~/myna` by default, or `$MYNA_HOME`. Put it in git or a synced folder (iCloud, Dropbox) if you work on more than one machine. It holds one folder per **client**, named with a short slug:

```
~/myna/
  acme/
    client.conf              settings, link rules, matching rules (section 3)
    events/
      work-laptop/           one folder per machine, written only by that machine
        2026-11.jsonl        events written in November (section 2)
        2026-12.jsonl
      home-mini/
        2026-12.jsonl
  globex/
    client.conf
    events/...
```

A client is whoever the work is for. For an employee that's simply the employer, and there may be only one.

**One folder per machine.** A machine only ever appends to its own folder (`$MYNA_MACHINE`, else a name made from the hostname once and kept in `~/.config/myna/machine`). Two machines syncing one store never write the same file, so sync never conflicts. Reading a client means reading every machine's files.

**One file per month written.** A file holds the events written that month, whatever day they bill to. Splitting by month only keeps files small; tools read them all.

---

## 2. Log files

UTF-8 text, LF line endings, one **event** per line, each a JSON object. Lines are only ever appended: an edit is a new event, never a change to an old line. The current log is what you get by **replaying** every event of every machine in order of `at`.

```json
{"id":"hs2y63gz","at":"2026-11-30T10:00:00.000+02:00","op":"hours","day":"2026-11-30","hours":8,"by":"agent"}
{"id":"k3m9q2vx","at":"2026-11-30T10:00:00.000+02:00","op":"add","day":"2026-11-30","project":"Storefront - Checkout","text":"merged order totals that include shipping","refs":["ABC-123","web#45"],"by":"agent"}
{"id":"p7r2w4xn","at":"2026-11-30T10:07:00.000+02:00","op":"amend","target":"k3m9q2vx","base":"k3m9q2vx","text":"merged order totals that include shipping, with QA evidence","by":"agent"}
```

`myna schema` prints the JSON Schema. Every event has:

| Field | Meaning |
|---|---|
| `id` | Unique, 4–32 lowercase letters and digits (tools use 8 random ones). For `add`, it is the item's id |
| `at` | When the event was written: local time with its offset, `2026-11-30T10:00:00.000+02:00` |
| `op` | What it does, below |
| `by` | Who wrote it: `agent`, `human`, `suggest` (a proposal) or `import` |

| `op` | Fields | Does |
|---|---|---|
| `add` | `day`, `project`, `text`, optional `refs`, `hours`, `tags`, `draft`, `source` | Adds an item. `source` is the thing's key in the system it came from |
| `amend` | `target`, `base`, any of `day`, `project`, `text`, `refs`, `hours`, `tags`, `clear` | Changes the fields it carries. `refs` and `tags` replace the old set. `clear` empties `hours`, `refs` or `tags` |
| `remove` | `target`, `base` | Removes an item |
| `confirm` | `target`, `base` | A draft becomes a real item |
| `hours` | `day`, `base`, `hours` (or `clear: ["hours"]`) | Sets what a day bills |
| `close` | `from`, `to` | Marks a range invoiced. Changes inside it then need `--force`, and `check` flags any made later |

Anything else on a line is an error: an unknown field, a field the op doesn't take, a bad date or hours. A bad line is reported with its file and line, and skipped; it never stops the rest of the log from reading.

**`base`** is the id of the newest event for that item (or that day's hours) when the change was written. When two machines change the same item without seeing each other's change, their events share a `base`. The later one wins, and `check` names both until the item is changed again. Without `base`, an event just applies.

### Replaying

Events apply in order of `at`; events with the same `at` keep their order in the file. Every `add` applies before the other ops, so a machine whose clock ran behind still finds its item. An event that names an item no `add` created is an error.

The result is a list of **days**. Each has its hours and its **projects**, each project its **items**. Projects appear in the order a day first used them, and items in the order they were added. This is what reports and the pretty view (`myna ls`) show:

```
2026-11-26 8h
  Storefront - Checkout
    merged order totals that include shipping, with QA evidence  ABC-123 web#45
    built CSV export for the orders page  ABC-130 api#51
  Code review
    reviewed the date picker timezone fix  ABC-118 web#49
```

### Days

- **Hours** are what that day **bills**: `8` is 8 hours, `7.5` is seven and a half. `0` means the day is logged but not billed, for example a weekend day you chose not to charge.
- A day without hours bills the sum of its items' hours. When an item has no hours either, the day's hours are **unknown**, and reports flag it until it's settled.
- When a day has hours and its items do too, the items must add up to the day. A day is either **flat**, with hours only on the day, or **split**, with hours on every item.
- Tools that add the first item of a weekday also write an `hours` event with the client's `default`, so the log always says exactly what a day bills. On a weekend they leave it unset and ask.

### Projects

- A project is the name exactly as the client's tracker spells it, so reports can say "Storefront - Checkout". It needs no slug and no mapping.

### Items

- **One item is one piece of work.** Its text is a short phrase a client's manager would recognise, starting with a past-tense verb that says what happened ("merged", "wrote", "met"). The verb sets the item's **kind** (below).
- **Optional hours**, only when the item has its own.
- **Optional refs**: what the item is about (below).
- **Optional tags**: free labels for anything else. Tools keep them and don't interpret them, except `followup` (below).
- **Drafts** (`draft: true`) are proposals, for example from `suggest`. Reports count them and `check` lists them until they are confirmed or removed.
- Testing, QA evidence and review fixes for the same PR on the same day go into that PR's one item.
- **With `pr-items = period`** (section 3), a PR has one item per billing period. Later work on the PR goes into that item, and so does its merge: "fixed the export timeout" becomes "fixed and merged the export timeout", on the day it was logged. A second item for the PR is for different work, such as a rework after review or a new problem, and is tagged `followup`. `add` refuses the others, and `check` warns about any already logged. Reviews don't count, since each round of review is its own item.
- A meeting's length, when it matters, is part of its text: `met for weekly planning, 2h`. On a split day, the length is the item's hours instead.

### Kinds

Every item has a **kind**, taken from its leading verb. The text stays natural language, and the kind carries the rules: which refs an item needs, which sources find that kind of work, and how reports group it. People never write the kind. They write the verb, and the mapping does the rest.

| Kind | Built-in verbs | Refs | Found by the source |
|---|---|---|---|
| **shipped** | merged, released, deployed, shipped, launched | needs a PR or ticket. A PR ships once | GitHub merges |
| **built** | built, fixed, implemented, refactored, designed, prototyped, migrated, upgraded | needs a PR or ticket | git commits, open PRs |
| **reviewed** | reviewed, approved, tested | needs a PR | GitHub reviews |
| **researched** | investigated, researched, analysed, analyzed, evaluated, explored | | |
| **wrote** | wrote, drafted, documented, specified | should link the doc or ticket | docs edited (Notion, Google Docs) |
| **planned** | filed, planned, scoped, triaged, estimated | needs a ticket | tickets created in the tracker |
| **met** | met, ran, presented, interviewed, paired, mentored, demoed, attended | | calendar events |
| **supported** | supported, handled, responded, resolved | | |

- **Several leading verbs:** the most significant kind wins, in the table's order. "filed and merged the cleanup" is **shipped**, and "built, tested and released the export" is **shipped**. Only a run of verbs at the very start counts. In "investigated knip and built a script", "built" isn't leading, so the item is **researched**.
- **Unknown verbs** are an error in `check`, which names the kinds. The fix is either a rewording or a mapping in `client.conf` (`kind met = groomed`), saved once for that client.
- The kinds themselves are fixed. A fixed set keeps rules, sources and report grouping the same for every client. The verbs are what each client extends.

### Refs

A ref points at the thing an item is about. The file stores a short ref, and tools turn it into a link using `client.conf` (section 3). Short refs keep lines readable, and links survive a workspace or org being renamed.

| Ref | Shape | Example | Link |
|---|---|---|---|
| Ticket | `KEY-123` | `ABC-123` | the tracker's issue page |
| PR or issue | `repo#123`, where `repo` is an alias, a repo name, or `owner/repo` | `web#45`, `api#51`, `acme-co/docs#7` | `github.com/<owner>/<repo>/pull/123` (GitHub redirects to the issue when it is one) |
| Short link | `scheme:id`, for a scheme defined with `link` in `client.conf` | `notion:Order-totals-spec-1a2b`, `figma:abc123` | the scheme's template with `id` filled in |
| URL | `https://...` | `https://www.figma.com/file/abc` | itself |

Reports show tickets and PRs by their ref, and short links and URLs by what they point at ("Notion", "Figma", "Google Docs"), so a long doc id never becomes the link text.

A bare `#123` is **not** a valid ref, because repos number independently: a client with a few busy repos soon has a `#1289` in two of them. Tools that add items qualify a bare `#123` with the repo they're running in.

---

## 3. `client.conf`

`key = value` lines. `#` starts a comment, either at the start of a line or after whitespace. A blank value means "use the default". Agents change settings through the CLI (`myna config set`) so values are checked. The file stays readable and hand-editable.

```
name = Acme
period = semi-monthly
default = 8h
layout = grouped

tracker = linear
linear-workspace = acme
ticket-keys = ABC
github-org = acme-co
repo web = storefront
link notion = https://www.notion.so/acme/{}

kind met = groomed
routine = Weekly planning, Daily standup
meetings = collapse

match = path:~/clients/acme, github:acme-co, email:@acme.com
invoiced = 2026-11-01..2026-11-15
```

| Key | Default | Meaning |
|---|---|---|
| `name` | the folder slug | Display name in reports |
| `period` | `semi-monthly` | Billing period: `semi-monthly` (1st–15th, 16th–end), `monthly`, `weekly`, `biweekly` |
| `week-start` | `mon` | First day of a weekly or biweekly period |
| `period-anchor` | | Biweekly only: any date a period starts on |
| `default` | | Hours written onto a new day. Blank leaves new days without hours |
| `layout` | `grouped` | Report layout: `grouped` (day, project headings, bullets) or `flat` (one line per day) |
| `group` | `project` | What reports group items under: `project` (invoices) or `kind` (brag docs, weekly updates) |
| `theme` | `light` | Colours of the html report: `light`, `dark`, or `auto`, which follows the reader's system setting. Printing is always light |
| `pr-items` | `day` | How often a PR gets an item: `day`, one for each day it was worked on, or `period`, one per billing period (section 2, Items) |
| `meetings` | `list` | How reports show **met** items: `list` each one, `collapse` them into one line per project per day, or `omit` them. `omit` leaves the day's hours unchanged |
| `kind <kind>` | | More verbs for a kind, comma-separated: `kind met = groomed, synced` |
| `fallback <kind>` | `reviewed` → `Code review`, `met` → `Meetings` | Project for work of that kind that has no tracker project of its own |
| `routine` | | Recurring meetings, by calendar title. The calendar source adds them without asking each time |
| `sources` | `github` and the tracker | Which sources run for this client (section 6, Sources) |
| `tracker` | `none` | `linear`, `jira`, `github` or `none` |
| `linear-workspace` | | Linear's URL slug: `KEY-1` → `https://linear.app/<slug>/issue/KEY-1` |
| `jira-site` | | Jira host: `KEY-1` → `https://<site>/browse/KEY-1` |
| `ticket-keys` | | Comma-separated ticket prefixes. Blank accepts any `KEY-123`. Learned from the tracker or from history |
| `github-org` | | Default owner for `repo#123` refs without one, and the scope of GitHub searches |
| `repo <alias>` | | A short name for a repo: `repo web = storefront` or `= owner/name` |
| `link <scheme>` | | A short-link scheme: `link notion = https://www.notion.so/acme/{}` turns `notion:abc` into that URL with `abc` in place of `{}` |
| `link-hosts` | | More hosts that item URLs may point at, besides the client's tracker, GitHub and `link` templates |
| `match` | | Rules that tie a folder to this client (section 4) |
| `invoiced` | | Ranges already invoiced, `from..to`, comma-separated. Edits inside them are flagged |

**Learned values.** `ticket-keys`, `linear-workspace`, `repo` aliases and `match` rules are normally learned, not typed. They come from the tracker (Linear team keys and workspace slug, Jira project keys), from git (`origin` remotes), and from history (prefixes seen in branch names, commits and PR titles). A learned value is proposed to the user once and saved with a comment saying where it came from:

```
ticket-keys = ABC    # learned 2026-11-28 from Linear teams and 31 branch names
```

---

## 4. Which client a folder belongs to

When a command runs in a folder, the client is the first of these that matches:

1. `--client <slug>`, or `$MYNA_CLIENT`.
2. A `match = path:<folder>` rule covering the folder. The longest match wins.
3. A `github:<org>` rule matching the repo's `origin` remote.
4. An `email:@<domain>` rule matching the repo's `git config user.email`.

When nothing matches, or more than one client does, the tool asks instead of guessing. The answer is saved as a `match` rule, so it asks once per folder. `myna where` prints the client and the rule that picked it.

Inference only proposes, because the guesses break in common cases: an agency with one GitHub org for many clients, client work in a personal org, or unbilled open-source work.

---

## 5. Reports

A report is one client and one date range, rendered from a single model, so every format says the same thing.

| Format | For |
|---|---|
| `txt` | Pasting into an invoice email or portal. Refs are short, in brackets |
| `md` | Docs, PRs and chat. Refs are links |
| `html` | A self-contained page that prints cleanly to PDF. Refs are links. Light by default; the `theme` setting or `--theme dark` makes it dark, and `--theme auto` follows the reader's system |
| `csv` | Spreadsheets and invoicing tools: one row per item, with full URLs |
| `json` | Other tools: the whole model, refs resolved |

Every report ends with the total, which is the invoice total. Days whose hours are unknown make the report **incomplete**, and every format says so. Draft items in the range are counted under the total, so a report never bills a proposal silently.

Two options shape what a report shows, without changing the log:

- **`group`**: `project` lists each day with its projects, which suits an invoice. `kind` lists the whole range under Shipped, Built, Reviewed, Wrote and the other kinds, each item with its date and project, which suits a brag doc or a weekly update.
- **`meetings`**: `list` shows every meeting. `collapse` turns a day's meetings into one line per project ("met for daily standup and weekly planning, 2.5h"). `omit` leaves them out, as a brag doc usually would. Hours stay the same whichever option is chosen.

`myna today` and `myna last` cover the standup for now. A standup report (yesterday and today) is planned.

---

## 6. Commands

Built (`myna help` for the flags):

```
myna add <what> [refs...] [-p <project>] [-h 3h] [-d <date>] [--tag <t>]   add an item
myna amend <id|ref> [<what>] [refs...] [-p <project>] [-h 3h] [-d <date>] reword or move an item, keeping its refs and adding new ones
           [--move <date>] [--clear hours|refs|tags] [--tag <t>]          --move puts it on another day; --clear empties a field
myna remove <id|ref> | confirm <id>... | confirm --all [range]            remove an item; confirm drafts
myna hours <date> <h> [--flat]                                             set a day's billed hours; --flat clears its items' own hours
myna close <range>                                                         mark a range invoiced
myna today | last                                                          today's log; the last item logged
myna ls [range] [--style pretty|short|json|events] [--drafts]              the log; short shows ids
myna history <id|ref>                                                      every event for one item
myna report [range] [--format txt|md|html|csv|json] [--group project|kind] [--meetings list|collapse|omit] [--theme light|dark|auto] [--out <file>]
myna check [range]
myna suggest [range] [--write] [--json]                                    work in GitHub and git the log doesn't cover; --write adds it as drafts
myna projects [range] [--ref <ref>]                                        projects used so far; --ref finds the one a ticket or PR went under
myna sources [show <name> | new <name> [--store]]                          where an agent finds work (below)
myna merge <path>                                                          copy in another store's or machine's events
myna import <file>...                                                      add a log kept as text (appendix)
myna where [--save <slug>] | init <slug> | config [get|set] | clients | kinds | path | schema | version
```

`suggest` covers merged PRs (an item that doesn't say merged becomes an `amend`: one that day for the PR or its ticket, or, with `pr-items = period`, one for the PR earlier in the billing period unless its day is invoiced), reviews, open PRs that never appear, days with commits and nothing logged, and ticket keys in commits that no item that day names. Drafts come from PR titles, for the agent to reword. Projects come from earlier items with the same ticket or PR, or from the kind's `fallback`.

Without `--write` it only prints. With it, each add it can place in a project is written as a draft (`draft: true`, `by: suggest`), and the rest (amends, adds without a project, notes) are printed as before. Drafts set no day hours; confirming the first draft of a weekday that has no real item writes the default hours then. A draft that would break the log is printed instead of written. A removed draft counts as **dismissed**: `suggest` doesn't offer the same PR on that day again (any day, for an open PR), and says how many it left out. Running `--write` twice writes nothing new, since the drafts cover what it found.

Planned:

```
myna check --online         confirm every ref exists, and fetch titles
myna learn                  propose ticket keys, workspace slugs, repo aliases and match rules
myna mcp                    the same commands over MCP
```

`range` is `current` (the default), `prev`, `all`, a date, or `<from> <to>`. Every command takes `--client <slug>`; otherwise the client comes from section 4.

**How writing commands behave:**
- **A change that would break the log is refused** and nothing is written. Each change is checked against the replayed log before it's appended. Problems that were already there don't block it; only new ones do.
- **An item is named** by its id (`myna ls --style short`, `myna last`), or by a ref on one day (`-d`, default today).
- **Refs** can be given as arguments, as a two-space tail on the text, or as a `(ABC-1, #2)` bracket at the end. A bare `#123` takes the repo the command runs in: its `repo` alias, its name when it's in `github-org`, otherwise `owner/name`.
- **Project:** `-p`, else the `fallback` for the item's kind (reviews go to "Code review" and meetings to "Meetings"), else the command asks for `-p`.
- **One item per PR per day:** adding a second item for a PR that day is refused, with the `amend` command to use instead. With `pr-items = period`, so is a second item for a PR that has one on another day of the billing period, unless it is tagged `followup`.
- **A new weekday** gets the `default` hours. A weekend day is left without hours, and the command says to ask whether it bills.
- **Invoiced days** (`close`, or `invoiced` in `client.conf`) can't be changed without `--force`.
- **`by`** is `agent` when the command runs inside Claude Code (`CLAUDECODE` is set), else `human`. `MYNA_BY` overrides it (`agent`, `human`, `suggest`, `import`).

**Merging.** `myna merge <path>` takes another store, a client folder, an events folder or a single `.jsonl` file, and copies in every event this client doesn't have, by id. Events keep their machine's folder. Running it twice changes nothing. An id that turns up with different content is reported and skipped.

### Sources

No tool can know every system work happens in, so myna doesn't try. A **source** is a markdown recipe that an agent reads and follows: how to list the user's own work in one system for a range, and how to turn each piece into a draft item. Any system an agent can reach (an MCP connector, a CLI, an API) can be a source, without a change to myna.

- **Where they live**, later replacing earlier by name: built into myna (`github`, `linear`, `jira`, `calendar`, `notion`), then `<store>/sources/<name>.md` for every client, then `<store>/<client>/sources/<name>.md` for one.
- **Which run:** the client's `sources` setting, comma-separated. Blank means `github` plus the tracker.
- **The recipe:** front matter with `description`, `finds` (the kinds it finds) and `needs` (what the agent needs to reach it), then "Find work", "Turn it into items", optionally "Project for an item" (for trackers) and "Leave out". `myna sources new <name>` writes one to fill in.
- **The key:** every draft a recipe writes carries `--source <key>`, a stable id from the system (`calendar:<event id>`, `notion:<page id>@<day>`, `linear:filed:<KEY-1>`). An add whose key is already on an item, or on an item that was removed, is skipped and says so, with exit status 0: rerunning a source never logs the same thing twice, and what the user dropped stays dropped.
- **GitHub** is the one source with code behind it: its recipe is `myna suggest --write`.

---

## 7. Agents and distribution

The CLI is the product: one Go binary with no runtime, for macOS, Linux and Windows. Agents drive it through thin adapters:

- **Claude Code plugin:** a SessionStart hook (`myna hook session-start`) that, in a folder belonging to a client, tells Claude to log finished work, plus two skills: `log` (wording and fixing items, setting up a client) and `report` (invoices, weekly updates, brag docs, new sources). The plugin's `bin/myna` builds the binary from the plugin's own source when Go is installed, else runs the `myna` on the PATH.
- **Other agents:** the same CLI and skills work from OpenCode, Cursor, Codex and any agent that reads `AGENTS.md`. `myna hook session-start` prints the instruction as plain text, for harnesses that can inject a command's output at session start; `docs/agent-setup.md` covers each adapter.
- **MCP server** (`myna mcp`, planned): the same commands for MCP clients.

Releases are built with goreleaser (`.goreleaser.yaml`) for each platform.

---

## Appendix: importing a log kept as text

A log can also be written as text, in the layout of the pretty view (section 2): a date line with optional hours, two-space project lines, and four-space item lines with optional leading hours and refs after two spaces. Lines starting with `#` are comments. `myna import <file>...` turns such a file into events:

- An `hours` event for each day line with hours, then an `add` for each item, in file order, all with `by: import`. The pretty view of the imported days is then the file itself, and `import` says whether it is.
- Comments are dropped.
- A day the log already has is refused unless `--force`, so importing twice can't double the log.
