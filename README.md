<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/lockup-dark.svg">
    <img src="assets/lockup.svg" alt="myna" width="360">
  </picture>
</p>

# myna

> The myna is the bird that repeats everything it hears. This one sits beside you while you work and keeps a record of what you did.

myna is a log of finished work that your coding agent keeps for you. When the agent finishes a fix, a review, a spec or a migration, it writes one line saying what was done. At the end of the month that log is your itemised invoice attachment. At the end of the week, your status update. At review time, your brag doc.

```
2026-11-26 8h
  Storefront - Checkout
    merged order totals that include shipping, with QA evidence  ABC-123 web#45
    wrote the order totals spec  ABC-140 notion:Order-totals-spec-1a2b
  Code review
    reviewed the date picker timezone fix  ABC-118 web#49
  Meetings
    met for weekly planning, 2h
```

myna records **what** you did: one item per PR, ticket, doc or meeting per day, written by the agent that did the work, while it still remembers, and checked against GitHub before you invoice. Hours are a flat day rate unless you say otherwise.

## How it works

- **Your agent logs as it goes.** In a folder that belongs to a client, myna's instructions tell your agent to log each finished piece of work and tell you in one line what it wrote. You can also log by hand with `myna add`.
- **Every item is checked.** It starts with a past-tense verb (merged, built, reviewed, wrote, met) that says what kind of work it is, and carries refs that become links: `ABC-123` for a ticket, `web#45` for a PR. myna refuses anything that breaks the rules, such as a merge with no PR or ticket, a ticket key that isn't the client's, or a second item for one PR on one day.
- **Gaps are found for you.** Before an invoice, myna and your agent look through your **sources** (GitHub, your tracker, your calendar, your docs, anything else you add) for work the log misses, and write it as drafts for you to confirm.
- **One log, many reports.** The same log prints as plain text for an invoice email, a page that prints to PDF, Markdown, CSV or JSON, grouped by project for an invoice or by kind of work for a brag doc.
- **Plain files you own.** The log is a folder of append-only JSON Lines in `~/myna`, one folder per client, so you can sync it or keep it in git. Nothing ever rewrites a line, so two machines never conflict.

## Install

myna is one binary with no runtime, for macOS, Linux and Windows. With Go 1.23 or later:

```sh
go install github.com/costasmicha/myna/cmd/myna@latest
```

Or download a build for your platform from [Releases](https://github.com/costasmicha/myna/releases).

For Claude Code, add the plugin:

```sh
claude plugin marketplace add costasmicha/myna
claude plugin install myna@myna
```

Using OpenCode, Cursor, Codex or another agent? The same binary works there; [docs/agent-setup.md](docs/agent-setup.md) has the setup for each.

Working from a clone? `ln -s "$PWD/bin/myna" ~/bin/myna` puts the clone's `myna` on your PATH. It builds on first run and rebuilds whenever the source changes, and the Claude plugin uses the same launcher.

## Quick start

Tell myna about a client, from the folder that holds that client's repos:

```sh
myna init acme --name Acme --example linear     # a client on Linear and GitHub; plain `myna init acme` for none
myna where --save acme                          # this folder, and everything under it, is Acme work
myna config set github-org acme-co
myna config set linear-workspace acme
myna where                                      # check it
```

Or ask your agent to set the client up: it fills in what it can learn from git and the tracker, and asks you about the rest.

From then on, your agent logs as it works there. To see what it wrote:

```sh
myna today                  # what's logged today
myna last                   # the last item, with its id
myna ls                     # this billing period
```

## Everyday commands

```sh
myna add "merged order totals that include shipping" ABC-123 #45 -p "Storefront - Checkout"
myna add "reviewed the date picker fix" ABC-118 #49        # reviews go under "Code review" by themselves
myna amend #45 "merged order totals that include shipping, with QA evidence"
myna amend k3m9q2vx -p "Storefront - Payments"             # items have ids: myna ls --style short shows them
myna remove k3m9q2vx
myna hours 2026-11-27 4h                                   # a half day
myna history k3m9q2vx                                      # everything that happened to one item
```

A bare `#45` takes the repo you're in. `myna help` lists every command and flag. Ranges are `current` (this billing period, the default), `prev`, `all`, a date, or `<from> <to>`.

## Invoicing

Ask your agent for the invoice log, and the report skill walks through it with you. By hand, for the period that just ended:

```sh
myna suggest prev --write   # merged PRs, reviews and open PRs the log misses, written as drafts
myna ls prev --drafts       # reword them (myna amend), then myna confirm <id>, or myna remove <id>
myna check prev             # wording, refs and hours
myna report prev            # plain text for the invoice; --out invoice.html for a page that prints to PDF
myna close prev             # once it's sent: changes in the period now need --force
```

For a weekly update or a brag doc: `myna report 2026-11-23 2026-11-29 --group kind --meetings omit --format md`.

## Sources

Work happens in more places than any tool can know about, so myna doesn't try. A **source** is a short markdown recipe that an agent reads and follows: how to find your work in one system, and how to turn each piece into a draft item. myna comes with GitHub, Linear, Jira, calendar and Notion:

```sh
myna sources                        # the ones this client uses, and the rest
myna sources show calendar          # read a recipe
myna config set sources github, linear, calendar
```

Add your own for anything an agent can reach:

```sh
myna sources new internal-wiki    # a recipe to fill in, in ~/myna/<client>/sources/, switched on for this client
```

Or ask your agent to write it with you. Each draft a recipe writes carries a `--source` key, the thing's id in its own system, so running a recipe again never logs the same thing twice, and a draft you removed stays out. A recipe with a built-in's name replaces the built-in.

## Your data

```
~/myna/                              the store ($MYNA_HOME): sync it, or keep it in git
  acme/
    client.conf                      settings: period, default hours, tracker, link rules
    sources/internal-wiki.md         your own recipes, for this client
    events/
      work-laptop/2026-11.jsonl      what this machine wrote in November
      home-mini/2026-11.jsonl        what another machine wrote
~/.config/myna/machine               this machine's name; stays out of the store
```

Each machine appends only to its own folder, so iCloud, Dropbox or git sync the store without conflicts. To join two stores that were never synced, run `myna merge <other store>` on one of them; running it twice changes nothing. If both machines changed the same item, `myna check` says so until you amend it.

Already keep a log as text, in the layout above? `myna import <file>` brings it in. [`SPEC.md`](SPEC.md) describes every event, rule and setting.

## Works with your agent

myna is a CLI under everything else, so any agent that can run a shell command can keep the log. The difference is how it is told to: a session hook, an `AGENTS.md` snippet, a Cursor rule, or a skill.

| Agent | What to install |
|---|---|
| Claude Code | The plugin: `claude plugin marketplace add costasmicha/myna`, then `claude plugin install myna@myna` |
| OpenCode | The two skills in `.opencode/skills/`, and the instruction snippet in `AGENTS.md` |
| Cursor | The snippet in `.cursor/rules/myna.mdc` or `AGENTS.md`; optional `sessionStart` hook |
| Codex | The snippet in `AGENTS.md` (or `~/.codex/AGENTS.md` for every project) |
| Anything that reads `AGENTS.md` | The snippet |

[docs/agent-setup.md](docs/agent-setup.md) has the setup for each, the instruction snippet, and how to check it is working.

## The Claude Code plugin

| Part | Does |
|---|---|
| `hooks/hooks.json` | Runs `myna hook session-start`: in a folder that belongs to a client, tells the agent to log finished work. Prints nothing anywhere else |
| `skills/log` | Picking the project, wording an item, fixing one, setting up a client |
| `skills/report` | Invoices (sources, drafts, check, report, close), weekly updates, brag docs, and adding a source |
| `bin/myna` | Finds or builds the binary. The Claude plugin's skills call this copy by path, so another `myna` on your PATH can't take over |

## Development

```sh
go test ./...
claude plugin validate .
goreleaser release --snapshot --clean        # every platform's binary, into dist/
```

Releases are made with [release-please](https://github.com/googleapis/release-please) from [conventional commits](https://www.conventionalcommits.org/): `fix:` makes a patch release and `feat:` a minor one (while the version is below 1.0.0, a breaking change does too), and both go in the release notes. Pull requests are squash-merged, so their titles become those commits: see [CONTRIBUTING.md](CONTRIBUTING.md) for the format. On `main`, the release workflow keeps a "chore(release): vX.Y.Z" pull request open; merging it bumps the version in the plugin's `plugin.json` and `.release-please-manifest.json`, updates `CHANGELOG.md`, tags the release and attaches every platform's build to it.

The code is in `internal/myna/`:

| File | Holds |
|---|---|
| `events.go` | The event schema and its strict decoder |
| `fold.go` | Replaying events into days, projects and items |
| `check.go` | The rules a log follows |
| `cli.go` | Every command |
| `render.go` | Reports in txt, md, html, csv and json |
| `suggest.go` | The GitHub and git source |
| `sources.go`, `sources/*.md` | Recipes, and the built-in ones |

## License

The code is [MIT](LICENSE). The file format (SPEC.md sections 1–4) is public domain (CC0), so anyone can write tools for it.
