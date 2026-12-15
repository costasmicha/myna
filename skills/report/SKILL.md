---
name: report
description: Reports from myna. Use for an invoice attachment for a billing period (gaps found first), a weekly update, a brag doc, or adding a new source of work.
---

# Reports

Every report renders the same log. Run `myna` as the log skill says: `"${CLAUDE_PLUGIN_ROOT}/bin/myna"` in Claude Code, or `myna` on your PATH. Items are worded by the log skill's rules.

## Invoice

The invoice attachment is what the client sees next to the invoice, so it has to be **complete** (every piece of work in the period has an item) and **settled** (every day has its hours).

### 1. Settle the range

The range is the current billing period (`myna config get period`) unless the user names another: `prev`, a date, or `<from> <to>`. Use the same range in every command below.

### 2. Find the gaps

Work reaches the log from **sources**: GitHub, the tracker, the calendar, docs, and whatever else the user has added. Each is a recipe; `myna sources` lists the ones this client uses first.

1. For each source this client uses, read it with `myna sources show <name>` and follow its "Find work" and "Turn it into items" parts for the range. They write **drafts** (`myna add ... --draft --source <key>`). The key is the thing's id in its system, so a rerun skips what's already logged or was removed: `skipped ...` is expected. When a source needs a connector or tool this session lacks, say so and ask the user about that work instead.
2. Reword each draft by the log skill's rules with `myna amend <id> "<item>"`. Drafts come from titles (PR titles, ticket titles, event names), so they read like titles until reworded.
3. Ask the user about work no source covers.
4. Show the user every gap in one list: the drafts (`myna ls <range> --drafts`) and the commands the sources printed, each with its date, project and wording. Leave a gap out only when an existing item already covers it, or a release item does.
5. For what the user keeps: `myna confirm <id>...` for drafts (`myna confirm --all <range>` when they keep them all), and run the printed commands. For what they drop: `myna remove <id>`; a removed draft stays out of later runs.

Done when every source has run, and `myna ls <range> --drafts` is empty.

### 3. Check the log

Run `myna check <range>`. Fix errors in items you or the user wrote. For each weekend day without hours, ask whether it bills, then `myna hours <date> <h>`, using `0h` to leave it unbilled.

When `check` says a PR has items on several days, the client would read them as the same line twice. Show the user the items it lists. If they are the same work, fold them into one item: reword the one to keep with `myna amend <id>`, then `myna remove` the others. If an item is different work, such as a rework after review, tag it with `myna amend <id> --tag followup`.

Done when `myna check <range>` prints `ok`.

### 4. Produce the report

`myna report <range>` prints the plain-text version, for pasting into an invoice email or portal. For a file: `--out invoice.html` (prints cleanly to PDF), `.md`, `.csv` or `.json`. The html page is light; `--theme dark` makes it dark, `--theme auto` follows the reader's system, and the client's `theme` setting changes the default. Meetings follow the client's `meetings` setting; `--meetings collapse` puts each day's meetings on one line.

Hand over the text in a code block, or the file path. Its `Total:` line is the invoice total, so ask the user to check the invoice says the same.

### 5. Close the range

When the user says the invoice is sent, run `myna close <range>`. Changes inside it then need `--force`, and `check` flags any made later.

## Weekly update or brag doc

`myna report <range> --group kind --meetings omit --format md` lists the range under Shipped, Built, Reviewed, Wrote and the other kinds, each item with its date and project, and leaves meetings out. For a weekly update, the range is the last 7 days (`myna report 2026-11-23 2026-11-29 ...`); for a brag doc, the review period. `--format html --out <file>` makes something to share.

Hours don't matter here, so the invoice steps are optional. When the user wants it complete, run step 2 first.

## Adding a source

When the user wants work from somewhere new (a time tracker, a chat tool, a CRM, a spreadsheet), `myna sources new <name>` writes a recipe to fill in, in the client's folder (`--store` for every client), and switches it on for the client. Fill it in with the user: which tool or command reaches the system, the query for their own work in a range, and how each result becomes an item with a stable `--source <name>:<id>` key. A built-in's name (`myna sources new calendar`) starts from that built-in, to customise it.

Done when the recipe has run once on a recent range and the user has seen its drafts.
