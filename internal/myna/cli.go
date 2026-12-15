package myna

import (
	"embed"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strings"
)

// The myna CLI. The format and every rule it enforces are in SPEC.md.

//go:embed examples/*.conf
var examples embed.FS

// Version is set at build time (-ldflags "-X github.com/costasmicha/myna/internal/myna.Version=v0.3.0").
var Version = "dev"

const help = `myna: a log of finished work, for invoices, standups and brag docs

Writing (each appends events; nothing is ever rewritten):
  myna add <what> [refs...] [-p <project>] [-h 3h] [-d <date>] [--tag <t>]...
           [--draft] [--source <key>]       a draft from a source; the key keeps it from being logged twice
  myna amend <id|ref> [<what>] [refs...] [-p <project>] [-h 3h] [-d <date>] [--tag <t>]...
             [--move <date>]                put the item on another day
             [--clear hours|refs|tags]      empty a field; refs or tags given with it replace the old
  myna remove <id|ref> [-d <date>]
  myna confirm <id>... | --all [range]      a draft becomes a real item
  myna hours <date> <h> [--flat]            set a day's billed hours (0h leaves it unbilled);
                                            --flat also clears its items' own hours
  myna close <range>                        mark a range invoiced

Reading:
  myna today | last [--json]                today's log; the last item logged
  myna ls [range] [--style pretty|short|json|events] [--drafts]
  myna history <id|ref> [-d <date>]         every event for one item
  myna report [range] [--format txt|md|html|csv|json] [--group project|kind]
              [--meetings list|collapse|omit] [--layout grouped|flat] [--out <file>]
              [--theme light|dark|auto]     html only: light by default; auto follows the system
  myna check [range]
  myna suggest [range] [--write] [--json]   work in GitHub and git the log doesn't cover yet;
                                            --write adds it as drafts to reword and confirm
  myna projects [range] [--ref <ref>]       projects used so far; --ref finds a ticket's or PR's
  myna sources [show <name> | new <name>]   where an agent finds work: recipes to follow, yours included

Stores:
  myna merge <path>                         join another machine's or store's events (safe to repeat)
  myna import <file>... [--force]           add a log kept as text (the layout myna ls prints)
  myna where [--save <slug>] | init <slug> [--name <n>] [--example <e>]
  myna config [get <key> [name] | set <key> [name] <value>]
  myna clients | kinds | path | schema | version

range: current (default) | prev | all | <date> | <from> <to>
refs: KEY-123, repo#123 (a bare #123 takes the repo you're in), scheme:id, or a URL
Every command takes --client <slug>. The store is $MYNA_HOME, default ~/myna. See SPEC.md.`

// Main runs one command with the real environment and returns the exit code.
func Main(args []string) int { return osEnv().Main(args) }

type command func(e *Env, args []string) int

var commands map[string]command

func init() {
	commands = map[string]command{
		"add": cmdAdd, "amend": cmdAmend, "remove": cmdRemove, "confirm": cmdConfirm, "hours": cmdHours, "close": cmdClose,
		"today": cmdToday, "last": cmdLast, "ls": cmdLs, "history": cmdHistory, "report": cmdReport, "check": cmdCheck,
		"suggest": cmdSuggest, "projects": cmdProjects, "merge": cmdMerge, "import": cmdImport, "where": cmdWhere,
		"init": cmdInit, "config": cmdConfig, "clients": cmdClients, "kinds": cmdKinds, "path": cmdPath,
		"schema": cmdSchema, "version": cmdVersion, "hook": cmdHook, "sources": cmdSources,
	}
}

func (e *Env) Main(argv []string) (code int) {
	if len(argv) == 0 || commands[argv[0]] == nil {
		fmt.Fprintln(e.Stdout, help)
		if len(argv) > 0 && !contains([]string{"help", "--help", "-h"}, argv[0]) {
			return 1
		}
		return 0
	}
	defer func() {
		if r := recover(); r != nil {
			u, ok := r.(userError)
			if !ok {
				panic(r)
			}
			fmt.Fprintf(e.Stderr, "myna: %s\n", u)
			code = 1
		}
	}()
	return commands[argv[0]](e, argv[1:])
}

// ---- arguments ----

type opts struct {
	pos   []string
	vals  map[string]string
	multi map[string][]string
	bools map[string]bool
}

// parseFlags reads flags from spec: "name" takes a value, "name!" is a switch, "name+" repeats.
// Each flag is listed with its spellings, e.g. {"-p", "--project"}: "project".
func parseFlags(args []string, spec map[string]string) opts {
	o := opts{vals: map[string]string{}, multi: map[string][]string{}, bools: map[string]bool{}}
	spec["--client"] = "client"
	for i := 0; i < len(args); i++ {
		key, ok := spec[args[i]]
		switch {
		case !ok:
			o.pos = append(o.pos, args[i])
		case strings.HasSuffix(key, "!"):
			o.bools[strings.TrimSuffix(key, "!")] = true
		default:
			if i+1 >= len(args) {
				fail("%s needs a value", args[i])
			}
			i++
			if strings.HasSuffix(key, "+") {
				k := strings.TrimSuffix(key, "+")
				o.multi[k] = append(o.multi[k], args[i])
			} else {
				o.vals[key] = args[i]
			}
		}
	}
	return o
}

func (o opts) has(k string) bool { _, ok := o.vals[k]; return ok }

var spaceRe = regexp.MustCompile(`\s+`)

func clean(s string) string { return strings.TrimSpace(spaceRe.ReplaceAllString(s, " ")) }

type ctx struct {
	client *Client
	conf   *Conf
	rule   string
}

func (e *Env) context(o opts) ctx {
	c, rule := e.resolveClient(o.vals["client"])
	for _, p := range c.Problems {
		e.warn("%s", p)
	}
	return ctx{c, c.Conf, rule}
}

// loadLog reads and replays a client's events. Lines that aren't valid events are errors.
func loadLog(c *Client) *Log {
	events, problems := readEvents(c)
	l := fold(events)
	l.Errors = append(problems, l.Errors...)
	return l
}

var bracketRe = regexp.MustCompile(`\s*\(([^()]*)\)$`)

// collectRefs reads refs from the command line: positional args, a two-space tail on the text,
// or a "(ABC-1, #2)" bracket at the end. A bare #123 takes the repo the command runs in.
func (e *Env) collectRefs(what string, extra []string, c *Conf) (string, []string) {
	text, refs := splitRefs(strings.TrimSpace(what))
	if m := bracketRe.FindStringSubmatchIndex(text); m != nil {
		parts := list(text[m[2]:m[3]])
		if len(parts) > 0 && all(parts, func(p string) bool { return refKind(p) != "" }) {
			refs = append(refs, parts...)
			text = text[:m[0]]
		}
	}
	for _, a := range extra {
		refs = append(refs, strings.FieldsFunc(a, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })...)
	}
	token := ""
	if some(refs, func(r string) bool { return refKind(r) == "bare" }) {
		token = repoToken(e.gitInfo(e.Cwd), c)
	}
	out := []string{}
	for _, r := range refs {
		switch refKind(r) {
		case "":
			fail("%q isn't a ref (want KEY-123, repo#123, scheme:id or a URL)", r)
		case "bare":
			if token == "" {
				fail("%s needs its repo: run this inside the repo, or write it as repo%s", r, r)
			}
			r = token + r
		}
		out = append(out, r)
	}
	return clean(text), uniq(out)
}

// by is who is writing: an agent when the command runs inside Claude Code, else a person.
func (e *Env) by() string {
	if b := e.Getenv("MYNA_BY"); contains(bys, b) {
		return b
	}
	if e.Getenv("CLAUDECODE") != "" {
		return "agent"
	}
	return "human"
}

func (e *Env) event(l *Log, op string) Event {
	id := newID()
	for l.byID[id] != nil {
		id = newID()
	}
	now := e.Now()
	return Event{ID: id, At: formatAt(now), Op: op, By: e.by(), at: now, machine: e.machine(), where: "new"}
}

// write appends events, but only when they add no check errors, so a bad change writes nothing.
// Errors that were already in the log don't block it; only new ones do.
func (e *Env) write(cx ctx, l *Log, force bool, events ...Event) *Log {
	fresh, next := freshErrors(cx, l, events)
	if len(fresh) > 0 && !force {
		fail("nothing written, because the change would break the log:\n  %s", strings.Join(fresh, "\n  "))
	}
	e.appendEvents(cx.client, events)
	return next
}

// freshErrors is the check errors the events would add to the log, and the log with them.
func freshErrors(cx ctx, l *Log, events []Event) ([]string, *Log) {
	all := [2]string{"0000-01-01", "9999-12-31"}
	before, _ := checkLog(l, cx.conf, all)
	next := fold(append(append([]Event(nil), l.Events...), events...))
	after, _ := checkLog(next, cx.conf, all)
	count := map[string]int{}
	for _, b := range before {
		count[b]++
	}
	var fresh []string
	for _, a := range after {
		if count[a] > 0 {
			count[a]--
		} else {
			fresh = append(fresh, a)
		}
	}
	return fresh, next
}

func (e *Env) refuseClosed(cx ctx, l *Log, date string, force bool) {
	if l.closedOn(date, cx.conf) && !force {
		fail("%s is already invoiced; pass --force to change it anyway", date)
	}
}

func itemLine(it *Item) string {
	s := it.Text
	if it.Hours != nil {
		s = formatHours(*it.Hours) + " " + s
	}
	if len(it.Refs) > 0 {
		s += "  " + strings.Join(it.Refs, " ")
	}
	return s
}

// findItem is the item an amend, remove or history names: its id, or a ref on one day.
func (e *Env) findItem(l *Log, c *Conf, target, date string, dateGiven bool) *Item {
	if it := l.byID[target]; it != nil && !it.removed {
		return it
	}
	if refKind(target) == "" {
		fail("no item has the id %s (ids are in myna ls --style short)", target)
	}
	_, refs := e.collectRefs("x", []string{target}, c)
	ref := refs[0]
	var hits []*Item
	for _, it := range l.itemsOn(date) {
		if some(it.Refs, func(r string) bool { return r == ref || (refKind(r) == "pr" && prKey(r, c) == prKey(ref, c)) }) {
			hits = append(hits, it)
		}
	}
	if len(hits) == 1 {
		return hits[0]
	}
	if len(hits) > 1 {
		var ids []string
		for _, h := range hits {
			ids = append(ids, h.ID)
		}
		fail("%s is on %d items on %s; name one by id (%s)", ref, len(hits), date, strings.Join(ids, ", "))
	}
	hint := ""
	if !dateGiven {
		hint = " (pass -d for another day)"
	}
	fail("no item on %s has %s%s", date, ref, hint)
	return nil
}

// ---- writing ----

func cmdAdd(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"-p": "project", "--project": "project", "-h": "hours", "--hours": "hours", "-d": "date", "--date": "date", "--tag": "tag+", "--draft": "draft!", "--source": "source", "--force": "force!"})
	if len(o.pos) == 0 {
		fail("usage: myna add <what> [refs...] [-p <project>] [-h 3h] [-d <date>] [--draft] [--source <key>]")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	// A source key names the thing in its own system, so the same thing is never logged twice,
	// and a draft the user removed isn't drafted again. Skipping isn't a failure: sources rerun.
	if key := o.vals["source"]; key != "" {
		if !sourceKeyRe.MatchString(key) {
			fail("--source takes one word of up to 200 characters, like calendar:<event id>")
		}
		if it, dismissed := l.bySource(key); it != nil && !o.bools["force"] {
			if dismissed {
				e.out("skipped %s: it was logged as %s and removed, so it stays out", key, it.ID)
			} else {
				e.out("skipped %s: already logged as %s on %s\n  %s", key, it.ID, it.Day, itemLine(it))
			}
			return 0
		}
	}
	date := e.resolveDate(o.vals["date"])
	text, refs := e.collectRefs(o.pos[0], o.pos[1:], cx.conf)
	if text == "" {
		fail("the item has no text")
	}
	kind := kindOf(text, cx.conf)
	project := clean(o.vals["project"])
	if project == "" {
		project = cx.conf.Fallbacks[kind]
	}
	if project == "" {
		fail(`which project is this for? Pass -p "<project>", spelled as the tracker has it`)
	}
	e.refuseClosed(cx, l, date, o.bools["force"])

	var prs []string
	for _, r := range refs {
		if refKind(r) == "pr" {
			prs = append(prs, prKey(r, cx.conf))
		}
	}
	for _, it := range l.itemsOn(date) {
		for _, r := range it.Refs {
			if refKind(r) == "pr" && contains(prs, prKey(r, cx.conf)) && !o.bools["force"] {
				fail("%s already has an item for %s (%s), so fold the new work into it:\n  %s\n  myna amend %s \"<the whole item, reworded>\"", date, r, it.ID, itemLine(it), it.ID)
			}
		}
	}
	// With pr-items = period, the same goes for the rest of the billing period, except for different
	// work on the PR, which says so with the followup tag.
	if kind != "reviewed" && !contains(o.multi["tag"], followupTag) && !o.bools["force"] {
		if it, r := itemThisPeriod(l, cx.conf, date, prs); it != nil {
			fail("%s already has an item this billing period, on %s (%s), so fold the new work into it:\n  %s\n  myna amend %s \"<the whole item, reworded>\"\nIf this is different work, such as a rework after review, add it with --tag %s",
				r, it.Day, it.ID, itemLine(it), it.ID, followupTag)
		}
	}

	ev := e.event(l, "add")
	ev.Day, ev.Project, ev.Text, ev.Refs, ev.Tags, ev.Draft, ev.Source = date, project, text, refs, o.multi["tag"], o.bools["draft"], o.vals["source"]
	if ev.Draft {
		ev.By = "suggest"
	}
	if o.has("hours") {
		ev.Hours = ptr(hoursArg(o.vals["hours"]))
	}
	events := []Event{}
	// A day is new until it has hours or a real item: drafts don't count, since they set no hours.
	d := l.day(date)
	newDay := d == nil || (d.Hours == nil && all(l.itemsOn(date), func(x *Item) bool { return x.Draft }))
	weekend := newDay && isWeekend(date)
	if h := e.newDayHours(cx, l, date, ev.Hours != nil || ev.Draft); h != nil { // drafts set no hours; confirm does
		events = append(events, *h)
	}
	ev.ID = uniqueAgainst(l, ev.ID, events)
	events = append(events, ev)
	l = e.write(cx, l, o.bools["force"], events...)
	if kind == "" {
		kind = "unknown kind"
	}
	what := "added"
	if ev.Draft {
		what = "added draft"
	}
	e.out("%s %s to %s (%s, %s)\n  %s", what, ev.ID, date, kind, project, itemLine(l.byID[ev.ID]))
	if weekend && ev.Hours == nil && !ev.Draft {
		e.warn("%s is a %s: ask whether it bills, then myna hours %s <h> (0h to leave it unbilled)", date, weekdayName(date), date)
	}
	return 0
}

func uniqueAgainst(l *Log, id string, others []Event) string {
	for l.byID[id] != nil || some(others, func(o Event) bool { return o.ID == id }) {
		id = newID()
	}
	return id
}

const amendUsage = "usage: myna amend <id|ref> [<what>] [refs...] [-p <project>] [-h 3h] [-d <date>] [--move <date>] [--clear hours|refs|tags] [--tag <t>]"

func cmdAmend(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"-p": "project", "--project": "project", "-h": "hours", "--hours": "hours", "-d": "date", "--date": "date",
		"--tag": "tag+", "--move": "move", "--clear": "clear+", "--force": "force!"})
	if len(o.pos) == 0 || (len(o.pos) == 1 && !o.has("hours") && !o.has("project") && !o.has("move") && len(o.multi["tag"]) == 0 && len(o.multi["clear"]) == 0) {
		fail(amendUsage)
	}
	clear := map[string]bool{}
	for _, f := range o.multi["clear"] {
		for _, x := range list(f) {
			if !contains(clearable, x) {
				fail("--clear takes %s, not %q", strings.Join(clearable, ", "), x)
			}
			clear[x] = true
		}
	}
	if clear["hours"] && o.has("hours") {
		fail("--clear hours and -h disagree; pass one of them")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	it := e.findItem(l, cx.conf, o.pos[0], e.resolveDate(o.vals["date"]), o.has("date"))
	e.refuseClosed(cx, l, it.Day, o.bools["force"])
	ev := e.event(l, "amend")
	ev.Target, ev.Base = it.ID, it.head
	var refs []string
	if len(o.pos) > 1 {
		var text string
		text, refs = e.collectRefs(o.pos[1], o.pos[2:], cx.conf)
		if text != "" && text != it.Text {
			ev.Text = text
		}
	}
	// Refs and tags add to the item's own, unless --clear says to start over with the ones given.
	if clear["refs"] {
		if len(refs) > 0 {
			ev.Refs = refs
		} else if len(it.Refs) > 0 {
			ev.Clear = append(ev.Clear, "refs")
		}
	} else if merged := uniq(append(append([]string{}, it.Refs...), refs...)); len(merged) != len(it.Refs) {
		ev.Refs = merged
	}
	if p := clean(o.vals["project"]); p != "" && p != it.Project {
		ev.Project = p
	}
	if o.has("hours") {
		ev.Hours = ptr(hoursArg(o.vals["hours"]))
	} else if clear["hours"] && it.Hours != nil {
		ev.Clear = append(ev.Clear, "hours")
	}
	if t := o.multi["tag"]; clear["tags"] {
		if len(t) > 0 {
			ev.Tags = uniq(t)
		} else if len(it.Tags) > 0 {
			ev.Clear = append(ev.Clear, "tags")
		}
	} else if len(t) > 0 {
		if tags := uniq(append(append([]string{}, it.Tags...), t...)); len(tags) != len(it.Tags) {
			ev.Tags = tags
		}
	}
	events := []Event{}
	movedFrom := ""
	if o.has("move") {
		to := e.resolveDate(o.vals["move"])
		if to != it.Day {
			e.refuseClosed(cx, l, to, o.bools["force"])
			ev.Day, movedFrom = to, it.Day
			// Moving onto a weekday with nothing real on it brings the default hours, as add does.
			if h := e.newDayHours(cx, l, to, it.Draft || ev.Hours != nil || (it.Hours != nil && !clear["hours"])); h != nil {
				events = append(events, *h)
			}
		}
	}
	if ev.Text == "" && ev.Refs == nil && ev.Project == "" && ev.Hours == nil && ev.Tags == nil && ev.Day == "" && len(ev.Clear) == 0 {
		e.out("%s already says that; nothing written", it.ID)
		return 0
	}
	ev.ID = uniqueAgainst(l, ev.ID, events)
	l = e.write(cx, l, o.bools["force"], append(events, ev)...)
	next := l.byID[it.ID]
	if movedFrom == "" {
		e.out("amended %s on %s (%s)\n  %s", it.ID, next.Day, next.Project, itemLine(next))
		return 0
	}
	e.out("moved %s from %s to %s (%s)\n  %s", it.ID, movedFrom, next.Day, next.Project, itemLine(next))
	if d := l.day(movedFrom); d != nil && d.Hours != nil && *d.Hours > 0 && len(l.itemsOn(movedFrom)) == 0 {
		e.warn("%s still bills %s but has no items now; ask the user what it was, or myna hours %s 0h", movedFrom, formatHours(*d.Hours), movedFrom)
	}
	if isWeekend(next.Day) && l.day(next.Day).Hours == nil && next.Hours == nil && !next.Draft {
		e.warn("%s is a %s: ask whether it bills, then myna hours %s <h> (0h to leave it unbilled)", next.Day, weekdayName(next.Day), next.Day)
	}
	return 0
}

// newDayHours is the hours event that gives a day the client's default when it gets its first real
// item: a weekday with no hours and nothing but drafts on it. skip is true when the item brings
// none (a draft, or an item with its own hours).
func (e *Env) newDayHours(cx ctx, l *Log, date string, skip bool) *Event {
	d := l.day(date)
	newDay := d == nil || (d.Hours == nil && all(l.itemsOn(date), func(x *Item) bool { return x.Draft }))
	if !newDay || skip || isWeekend(date) || cx.conf.Get("default") == "" {
		return nil
	}
	h := e.event(l, "hours")
	h.Day, h.Hours = date, ptr(hoursArg(cx.conf.Get("default")))
	return &h
}

func cmdRemove(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"-d": "date", "--date": "date", "--force": "force!"})
	if len(o.pos) != 1 {
		fail("usage: myna remove <id|ref> [-d <date>]")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	it := e.findItem(l, cx.conf, o.pos[0], e.resolveDate(o.vals["date"]), o.has("date"))
	e.refuseClosed(cx, l, it.Day, o.bools["force"])
	ev := e.event(l, "remove")
	ev.Target, ev.Base = it.ID, it.head
	e.write(cx, l, true, ev) // removing can only fix the log
	e.out("removed %s from %s (%s)\n  %s", it.ID, it.Day, it.Project, itemLine(it))
	return 0
}

func cmdConfirm(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--all": "all!", "--force": "force!"})
	if len(o.pos) == 0 && !o.bools["all"] {
		fail("usage: myna confirm <id>... | myna confirm --all [range]")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	var targets []*Item
	if o.bools["all"] {
		for _, d := range l.daysIn(e.resolveRange(o.pos, cx.conf)) {
			for _, p := range d.Projects {
				for _, it := range p.Items {
					if it.Draft {
						targets = append(targets, it)
					}
				}
			}
		}
		if len(targets) == 0 {
			e.out("no drafts to confirm")
			return 0
		}
	}
	for _, id := range o.pos {
		if o.bools["all"] {
			break
		}
		it := l.byID[id]
		if it == nil || it.removed {
			fail("no item has the id %s", id)
		}
		if !it.Draft {
			e.out("%s isn't a draft", id)
			continue
		}
		targets = append(targets, it)
	}
	for _, it := range targets {
		ev := e.event(l, "confirm")
		ev.Target, ev.Base = it.ID, it.head
		events := []Event{ev}
		// Drafts don't set a day's hours, so a removed draft can't leave a day billing for nothing.
		// The first real item of a weekday brings the default, as add does.
		if d := l.day(it.Day); d != nil && d.Hours == nil && !isWeekend(it.Day) && cx.conf.Get("default") != "" &&
			!some(l.itemsOn(it.Day), func(x *Item) bool { return !x.Draft }) {
			h := e.event(l, "hours")
			h.ID = uniqueAgainst(l, h.ID, events)
			h.Day, h.Hours = it.Day, ptr(hoursArg(cx.conf.Get("default")))
			events = append(events, h)
		}
		l = e.write(cx, l, o.bools["force"], events...)
		e.out("confirmed %s on %s (%s)\n  %s", it.ID, it.Day, it.Project, itemLine(l.byID[it.ID]))
	}
	return 0
}

func cmdHours(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--force": "force!", "--flat": "flat!"})
	if len(o.pos) != 2 {
		fail("usage: myna hours <date|today|yesterday> <h> [--flat]")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	date := e.resolveDate(o.pos[0])
	e.refuseClosed(cx, l, date, o.bools["force"])
	ev := e.event(l, "hours")
	ev.Day, ev.Base, ev.Hours = date, l.dayHead[date], ptr(hoursArg(o.pos[1]))
	events := []Event{ev}
	// --flat takes a split day back to flat: the day's hours, and no item keeps its own, in one
	// write. Clearing them one item at a time can't work, since a half-split day breaks the log.
	var split []*Item
	for _, it := range l.itemsOn(date) {
		if it.Hours != nil {
			split = append(split, it)
		}
	}
	if len(split) > 0 && !o.bools["flat"] {
		sum := 0.0
		for _, it := range split {
			sum += *it.Hours
		}
		if math.Abs(sum-*ev.Hours) > 0.001 {
			fail("%s is split: its items have their own hours, %s in all. Pass --flat to bill %s for the day and clear the items' hours", date, formatHours(sum), formatHours(*ev.Hours))
		}
	}
	if o.bools["flat"] {
		for _, it := range split {
			a := e.event(l, "amend")
			a.ID = uniqueAgainst(l, a.ID, events)
			a.Target, a.Base, a.Clear = it.ID, it.head, []string{"hours"}
			events = append(events, a)
		}
	}
	e.write(cx, l, o.bools["force"], events...)
	if o.bools["flat"] && len(split) > 0 {
		items := "its item no longer has its own hours"
		if len(split) > 1 {
			items = fmt.Sprintf("its %d items no longer have their own hours", len(split))
		}
		e.out("%s bills %s, and %s", date, formatHours(*ev.Hours), items)
		return 0
	}
	e.out("%s bills %s", date, formatHours(*ev.Hours))
	return 0
}

func cmdClose(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{})
	if len(o.pos) == 0 {
		fail("usage: myna close <range> (prev, a date, or <from> <to>)")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	r := e.resolveRange(o.pos, cx.conf)
	if r[0] == "0000-01-01" {
		fail("close takes a billing range, not all")
	}
	ev := e.event(l, "close")
	ev.From, ev.To = r[0], r[1]
	e.appendEvents(cx.client, []Event{ev})
	total := 0.0
	for _, d := range l.daysIn(r) {
		if h := dayHoursOf(d); h != nil {
			total += *h
		}
	}
	e.out("closed %s..%s (%s): changes there now need --force", r[0], r[1], formatHours(total))
	return 0
}

// ---- reading ----

func (e *Env) printDays(l *Log, days []*Day, style string) {
	switch style {
	case "", "pretty":
		fmt.Fprint(e.Stdout, formatPretty(days))
	case "short":
		for _, d := range days {
			for _, p := range d.Projects {
				for _, it := range p.Items {
					draft := ""
					if it.Draft {
						draft = " (draft)"
					}
					e.out("%s  %s  %s · %s%s", d.Date, it.ID, p.Name, itemLine(it), draft)
				}
			}
		}
	case "json":
		b, _ := json.MarshalIndent(nonNilDays(days), "", "  ")
		e.out("%s", b)
	case "events":
		dates := map[string]bool{}
		ids := map[string]bool{}
		for _, d := range days {
			dates[d.Date] = true
			for _, p := range d.Projects {
				for _, it := range p.Items {
					ids[it.ID] = true
				}
			}
		}
		for _, ev := range l.Events {
			if ids[ev.ID] || ids[ev.Target] || (ev.Op == "hours" && dates[ev.Day]) {
				fmt.Fprint(e.Stdout, string(encodeEvent(stripPlace(ev))))
			}
		}
	default:
		fail("unknown style %q (pretty, short, json, events)", style)
	}
}

// onlyDrafts is the days narrowed to their draft items.
func onlyDrafts(days []*Day) []*Day {
	var out []*Day
	for _, d := range days {
		nd := &Day{Date: d.Date, Hours: d.Hours}
		for _, p := range d.Projects {
			var items []*Item
			for _, it := range p.Items {
				if it.Draft {
					items = append(items, it)
				}
			}
			if len(items) > 0 {
				nd.Projects = append(nd.Projects, &Project{Name: p.Name, Items: items})
			}
		}
		if len(nd.Projects) > 0 {
			out = append(out, nd)
		}
	}
	return out
}

func nonNilDays(d []*Day) []*Day {
	if d == nil {
		return []*Day{}
	}
	return d
}

func cmdLs(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--style": "style", "-s": "style", "--json": "json!", "--drafts": "drafts!"})
	cx := e.context(o)
	l := loadLog(cx.client)
	for _, p := range l.Errors {
		e.warn("%s", p)
	}
	style := o.vals["style"]
	if o.bools["json"] {
		style = "json"
	}
	days := l.daysIn(e.resolveRange(o.pos, cx.conf))
	if o.bools["drafts"] {
		days = onlyDrafts(days)
		if style == "" {
			style = "short"
		}
	}
	e.printDays(l, days, style)
	return 0
}

func cmdToday(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--style": "style", "-s": "style", "--json": "json!"})
	cx := e.context(o)
	l := loadLog(cx.client)
	date := e.Today()
	style := o.vals["style"]
	if o.bools["json"] {
		style = "json"
	}
	days := l.daysIn([2]string{date, date})
	if len(days) == 0 && style != "json" {
		e.out("nothing logged for today (%s %s) yet", weekdayName(date), date)
		return 0
	}
	e.printDays(l, days, style)
	return 0
}

func cmdLast(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--json": "json!"})
	cx := e.context(o)
	it := loadLog(cx.client).last()
	if o.bools["json"] {
		b, _ := json.MarshalIndent(it, "", "  ")
		e.out("%s", b)
		return 0
	}
	if it == nil {
		e.out("nothing logged yet")
		return 0
	}
	e.out("%s %s, %s (%s)\n  %s", it.Day, weekdayName(it.Day), it.Project, it.ID, itemLine(it))
	return 0
}

func cmdHistory(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"-d": "date", "--date": "date"})
	if len(o.pos) != 1 {
		fail("usage: myna history <id|ref> [-d <date>]")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	it := l.byID[o.pos[0]]
	if it == nil {
		it = e.findItem(l, cx.conf, o.pos[0], e.resolveDate(o.vals["date"]), o.has("date"))
	}
	for _, ev := range l.Events {
		if ev.ID != it.ID && ev.Target != it.ID {
			continue
		}
		var parts []string
		if ev.Day != "" {
			parts = append(parts, "day "+ev.Day)
		}
		if ev.Project != "" {
			parts = append(parts, "project "+ev.Project)
		}
		if ev.Text != "" {
			parts = append(parts, fmt.Sprintf("%q", ev.Text))
		}
		if ev.Refs != nil {
			parts = append(parts, "refs "+strings.Join(ev.Refs, " "))
		}
		if ev.Hours != nil {
			parts = append(parts, formatHours(*ev.Hours))
		}
		if ev.Tags != nil {
			parts = append(parts, "tags "+strings.Join(ev.Tags, " "))
		}
		if len(ev.Clear) > 0 {
			parts = append(parts, "cleared "+strings.Join(ev.Clear, ", "))
		}
		e.out("%s  %-7s %-6s %s  %s", ev.At[:19], ev.Op, ev.By, ev.machine, strings.Join(parts, ", "))
	}
	return 0
}

func cmdReport(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--format": "format", "-f": "format", "--group": "group", "--meetings": "meetings", "--layout": "layout", "--theme": "theme", "--out": "out", "-o": "out"})
	cx := e.context(o)
	if t := o.vals["theme"]; t != "" && !contains(themes, t) {
		fail("unknown theme %q (light, dark, auto)", t)
	}
	format := o.vals["format"]
	if format == "" {
		if m := regexp.MustCompile(`\.(\w+)$`).FindStringSubmatch(o.vals["out"]); m != nil {
			format = m[1]
		} else {
			format = "txt"
		}
	}
	render := renderers[format]
	if render == nil {
		fail("unknown format %q (txt, md, html, csv, json)", format)
	}
	l := loadLog(cx.client)
	for _, p := range l.Errors {
		e.warn("%s", p)
	}
	r := e.resolveRange(o.pos, cx.conf)
	days := l.daysIn(r)
	if len(days) == 0 {
		fail("no entries for %s between %s and %s", cx.client.Slug, r[0], r[1])
	}
	if r[0] == "0000-01-01" { // "all": title it by the days it has
		r = [2]string{days[0].Date, days[len(days)-1].Date}
	}
	pick := func(k string) string {
		if v := o.vals[k]; v != "" {
			return v
		}
		return cx.conf.Get(k)
	}
	m := buildModel(days, cx.conf, r, pick("meetings"))
	if !m.Complete {
		e.warn("no hours yet for %s: ask, then myna hours <date> <h>", strings.Join(m.UnknownDays, ", "))
	}
	if m.Drafts > 0 {
		e.warn("%s not confirmed yet: myna ls --style short shows them, then myna confirm <id>", plural(m.Drafts, "draft"))
	}
	text := render(m, renderOpts{layout: pick("layout"), group: pick("group"), theme: pick("theme")})
	if o.vals["out"] == "" {
		fmt.Fprint(e.Stdout, text)
		return 0
	}
	out := o.vals["out"]
	if !filepath.IsAbs(out) {
		out = filepath.Join(e.Cwd, out)
	}
	if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
		fail("can't write %s: %v", o.vals["out"], err)
	}
	inc := ""
	if !m.Complete {
		inc = ", incomplete"
	}
	e.out("wrote %s (total %s%s)", o.vals["out"], formatHours(m.Total), inc)
	return 0
}

func cmdCheck(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{})
	cx := e.context(o)
	l := loadLog(cx.client)
	errs, warns := checkLog(l, cx.conf, e.resolveRange(o.pos, cx.conf))
	errs = append(append([]string{}, cx.client.Problems...), errs...)
	for _, x := range errs {
		e.out("error: %s", x)
	}
	for _, w := range warns {
		e.out("warning: %s", w)
	}
	if len(errs) > 0 {
		return 1
	}
	if len(warns) > 0 {
		e.out("ok (%s)", plural(len(warns), "warning"))
	} else {
		e.out("ok")
	}
	return 0
}

func cmdSuggest(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--json": "json!", "--write": "write!"})
	cx := e.context(o)
	l := loadLog(cx.client)
	r := e.resolveRange(o.pos, cx.conf)
	roots := e.rootsFor(cx.conf)
	top := ""
	if info := e.gitInfo(e.Cwd); info != nil {
		top = info.Top
	}
	res := e.suggest(l, cx.client, r, roots, top)
	var written []*Item
	if o.bools["write"] {
		written, res.Suggestions = e.writeDrafts(cx, l, res.Suggestions)
	}
	if o.bools["json"] {
		b, _ := json.MarshalIndent(map[string]any{"range": r, "suggestions": nonNilSuggestions(res.Suggestions), "written": nonNilItems(written),
			"dismissed": res.Dismissed, "repos": res.Repos, "client": res.Client}, "", "  ")
		e.out("%s", b)
		return 0
	}
	e.out("%s", e.formatSuggestions(res, r, cx.conf, roots, written...))
	return 0
}

// writeDrafts adds each add suggestion that has a project as a draft item, one event each, so a
// draft that would break the log is kept back as a suggestion instead of stopping the rest.
// Returns the drafts written and the suggestions still to handle by hand.
func (e *Env) writeDrafts(cx ctx, l *Log, ss []Suggestion) ([]*Item, []Suggestion) {
	var written []*Item
	var rest []Suggestion
	for _, s := range ss {
		if s.Action != "add" || s.Project == "" || l.closedOn(s.Date, cx.conf) {
			rest = append(rest, s)
			continue
		}
		ev := e.event(l, "add")
		ev.Day, ev.Project, ev.Text, ev.Refs, ev.Draft, ev.By = s.Date, s.Project, s.Text, s.Refs, true, "suggest"
		ev.Source = fmt.Sprintf("github:%s:%s@%s", s.Kind, s.Ref, s.Date)
		fresh, next := freshErrors(cx, l, []Event{ev})
		if len(fresh) > 0 {
			s.Note += " (not written as a draft: " + strings.Join(fresh, "; ") + ")"
			rest = append(rest, s)
			continue
		}
		e.appendEvents(cx.client, []Event{ev})
		l = next
		written = append(written, l.byID[ev.ID])
	}
	return written, rest
}

func nonNilSuggestions(s []Suggestion) []Suggestion {
	if s == nil {
		return []Suggestion{}
	}
	return s
}

func nonNilItems(s []*Item) []*Item {
	if s == nil {
		return []*Item{}
	}
	return s
}

// cmdProjects lists projects used so far, newest first. With --ref, only those of items carrying
// that ref, which is how an agent finds a ticket's project without asking the tracker again.
func cmdProjects(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--ref": "ref"})
	cx := e.context(o)
	l := loadLog(cx.client)
	rangeArgs := o.pos
	if len(rangeArgs) == 0 {
		rangeArgs = []string{"all"}
	}
	ref := o.vals["ref"]
	same := func(a string) bool {
		return a == ref || (refKind(a) == "pr" && refKind(ref) == "pr" && prKey(a, cx.conf) == prKey(ref, cx.conf))
	}
	type stat struct {
		n    int
		last string
	}
	seen := map[string]*stat{}
	var names []string
	for _, d := range l.daysIn(e.resolveRange(rangeArgs, cx.conf)) {
		for _, p := range d.Projects {
			for _, it := range p.Items {
				if ref != "" && !some(it.Refs, same) {
					continue
				}
				if seen[p.Name] == nil {
					seen[p.Name] = &stat{}
					names = append(names, p.Name)
				}
				s := seen[p.Name]
				s.n++
				s.last = max(s.last, d.Date)
			}
		}
	}
	if ref != "" && len(names) == 0 {
		fail("no item carries %s yet", ref)
	}
	sort.SliceStable(names, func(i, j int) bool { return seen[names[i]].last > seen[names[j]].last })
	for _, n := range names {
		e.out("%s  (%s, last %s)", n, plural(seen[n].n, "item"), seen[n].last)
	}
	return 0
}

// ---- stores ----

// cmdMerge copies in every event from another store, client folder, events folder or file that
// this client doesn't have yet. Events keep their ids, so merging twice changes nothing.
func cmdMerge(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{})
	if len(o.pos) == 0 {
		fail("usage: myna merge <store|client folder|events folder|file.jsonl>...")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	have := map[string]Event{}
	for _, ev := range l.Events {
		have[ev.ID] = ev
	}
	added, already := 0, 0
	var problems []string
	for _, src := range o.pos {
		if !filepath.IsAbs(src) {
			src = filepath.Join(e.Cwd, e.expandHome(src))
		}
		files := eventFilesIn(src, cx.client.Slug)
		if len(files) == 0 {
			fail("no event files (*.jsonl) in %s", src)
		}
		for _, f := range files {
			if strings.HasPrefix(f.path, cx.client.eventsDir()+string(os.PathSeparator)) {
				continue // our own files
			}
			evs, probs := readEventFile(f.path, f.machine)
			problems = append(problems, probs...)
			var fresh []Event
			for _, ev := range evs {
				if prev, ok := have[ev.ID]; ok {
					if string(encodeEvent(stripPlace(prev))) != string(encodeEvent(stripPlace(ev))) {
						problems = append(problems, fmt.Sprintf("%s: id %s is already used here by a different event; skipped", ev.where, ev.ID))
					}
					already++
					continue
				}
				have[ev.ID] = ev
				fresh = append(fresh, ev)
			}
			machine := f.machine
			if machine == "" {
				machine = e.machine()
			}
			for _, ev := range fresh {
				dir := filepath.Join(cx.client.eventsDir(), machine)
				_ = os.MkdirAll(dir, 0o755)
				fh, err := os.OpenFile(filepath.Join(dir, ev.At[:7]+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
				if err != nil {
					fail("can't write to %s: %v", dir, err)
				}
				_, _ = fh.Write(encodeEvent(stripPlace(ev)))
				fh.Close()
				added++
			}
		}
	}
	for _, p := range problems {
		e.warn("%s", p)
	}
	e.out("merged %s into %s (%d already here)", plural(added, "event"), cx.client.Slug, already)
	errs, _ := checkLog(loadLog(cx.client), cx.conf, [2]string{"0000-01-01", "9999-12-31"})
	if len(errs) > 0 {
		e.out("check finds %s now; run myna check all", plural(len(errs), "error"))
	}
	return 0
}

type eventFile struct{ path, machine string }

// eventFilesIn finds event files: a file itself, <dir>/*.jsonl, <dir>/<machine>/*.jsonl,
// <dir>/events/<machine>/*.jsonl, or <store>/<slug>/events/<machine>/*.jsonl.
func eventFilesIn(src, slug string) []eventFile {
	if st, err := os.Stat(src); err == nil && !st.IsDir() {
		m := ""
		if filepath.Base(filepath.Dir(filepath.Dir(src))) == "events" {
			m = filepath.Base(filepath.Dir(src))
		}
		return []eventFile{{src, m}}
	}
	for _, dir := range []string{filepath.Join(src, slug, "events"), filepath.Join(src, "events"), src} {
		var out []eventFile
		machines, _ := os.ReadDir(dir)
		for _, m := range machines {
			if m.IsDir() {
				files, _ := filepath.Glob(filepath.Join(dir, m.Name(), "*.jsonl"))
				sort.Strings(files)
				for _, f := range files {
					out = append(out, eventFile{f, m.Name()})
				}
			}
		}
		if len(out) > 0 {
			return out
		}
		if files, _ := filepath.Glob(filepath.Join(dir, "*.jsonl")); len(files) > 0 {
			sort.Strings(files)
			for _, f := range files {
				out = append(out, eventFile{f, ""})
			}
			return out
		}
	}
	return nil
}

// cmdImport turns a log kept as text into events: an hours event per day that has hours, then an
// add per item, in file order, so the pretty view prints the file back as it was.
func cmdImport(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--force": "force!"})
	if len(o.pos) == 0 {
		fail("usage: myna import <file>... [--force] (a log in the text form myna ls prints)")
	}
	cx := e.context(o)
	l := loadLog(cx.client)
	for _, path := range o.pos {
		if !filepath.IsAbs(path) {
			path = filepath.Join(e.Cwd, e.expandHome(path))
		}
		if strings.HasSuffix(path, ".jsonl") {
			fail("%s is already events; use myna merge %s", path, path)
		}
		text, err := os.ReadFile(path)
		if err != nil {
			fail("can't read %s", path)
		}
		days, errs := parseText(string(text), path)
		if len(errs) > 0 {
			fail("%s doesn't parse, so nothing was imported:\n  %s", path, strings.Join(errs, "\n  "))
		}
		var events []Event
		var taken []string
		items := 0
		for _, d := range days {
			if l.day(d.date) != nil {
				taken = append(taken, d.date)
			}
			if d.hours != nil {
				ev := e.event(l, "hours")
				ev.Day, ev.Hours, ev.By = d.date, d.hours, "import"
				events = append(events, ev)
			}
			for _, p := range d.projects {
				for _, it := range p.items {
					ev := e.event(l, "add")
					ev.ID = uniqueAgainst(l, ev.ID, events)
					ev.Day, ev.Project, ev.Text, ev.Refs, ev.Hours, ev.By = d.date, p.name, it.text, it.refs, it.hours, "import"
					events = append(events, ev)
					items++
				}
			}
		}
		if len(taken) > 0 && !o.bools["force"] {
			fail("the log already has %s, so importing %s would double them; pass --force to import anyway", strings.Join(taken, ", "), e.shown(path))
		}
		l = fold(append(append([]Event(nil), l.Events...), events...))
		e.appendEvents(cx.client, events)

		// The pretty view of what was imported should be the file itself, comments aside.
		var want []*Day
		for _, d := range days {
			nd := &Day{Date: d.date, Hours: d.hours}
			for _, p := range d.projects {
				np := &Project{Name: p.name}
				for _, it := range p.items {
					np.Items = append(np.Items, &Item{Text: it.text, Hours: it.hours, Refs: it.refs})
				}
				nd.Projects = append(nd.Projects, np)
			}
			want = append(want, nd)
		}
		var got []*Day
		for _, d := range days {
			got = append(got, l.day(d.date))
		}
		same := "it prints back exactly as the file has it"
		if formatPretty(got) != formatPretty(want) {
			same = "but it prints back differently from the file (days already in the log were merged in)"
		}
		e.out("imported %s: %s over %s, and %s", e.shown(path), plural(items, "item"), plural(len(days), "day"), same)
	}
	return 0
}

func cmdInit(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--name": "name", "--example": "example", "-e": "example"})
	if len(o.pos) != 1 || !regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`).MatchString(o.pos[0]) {
		fail("usage: myna init <slug> (lowercase letters, digits and dashes)")
	}
	slug := o.pos[0]
	dir := filepath.Join(e.storeRoot(), slug)
	confPath := filepath.Join(dir, "client.conf")
	if fileExists(confPath) {
		fail("%s already exists", confPath)
	}
	ex := o.vals["example"]
	if ex == "" {
		ex = "generic"
	}
	b, err := examples.ReadFile("examples/" + ex + ".conf")
	if err != nil {
		names, _ := examples.ReadDir("examples")
		var all []string
		for _, n := range names {
			all = append(all, strings.TrimSuffix(n.Name(), ".conf"))
		}
		fail("no example %q (%s)", ex, strings.Join(all, ", "))
	}
	text := string(b)
	if n := o.vals["name"]; n != "" {
		text = regexp.MustCompile(`(?m)^name =.*$`).ReplaceAllString(text, "name = "+n)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fail("can't create %s: %v", dir, err)
	}
	if err := os.WriteFile(confPath, []byte(text), 0o644); err != nil {
		fail("can't write %s: %v", confPath, err)
	}
	e.out("created %s\nnext: edit its settings, then run \"myna where --save %s\" in the folder that holds %s's repos", confPath, slug, slug)
	return 0
}

// setConf edits one client.conf line in place, keeping its comment, and refuses values that don't parse.
func setConf(c *Client, key, name, value string) string {
	before, _ := os.ReadFile(c.ConfPath)
	lines := strings.Split(strings.TrimSuffix(string(before), "\n"), "\n")
	pat := "^" + regexp.QuoteMeta(key)
	if name != "" {
		pat += `\s+` + regexp.QuoteMeta(name)
	}
	re := regexp.MustCompile(pat + `\s*=`)
	idx := -1
	for i, ln := range lines {
		if re.MatchString(strings.TrimSpace(ln)) {
			idx = i
			break
		}
	}
	comment := ""
	if idx != -1 {
		if m := regexp.MustCompile(`(\s+#.*)$`).FindStringSubmatch(lines[idx]); m != nil {
			comment = m[1]
		}
	}
	line := key
	if name != "" {
		line += " " + name
	}
	line += " = " + value + comment
	if idx == -1 {
		lines = append(lines, line)
	} else {
		lines[idx] = line
	}
	after := strings.Join(lines, "\n") + "\n"
	_, was := parseConf(string(before), c.ConfPath)
	_, now := parseConf(after, c.ConfPath)
	var fresh []string
	for _, p := range now {
		if !contains(was, p) {
			fresh = append(fresh, p)
		}
	}
	if len(fresh) > 0 {
		fail("not saved:\n  %s", strings.Join(fresh, "\n  "))
	}
	tmp := c.ConfPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(after), 0o644); err != nil {
		fail("can't write %s: %v", c.ConfPath, err)
	}
	if err := os.Rename(tmp, c.ConfPath); err != nil {
		fail("can't write %s: %v", c.ConfPath, err)
	}
	return line
}

func cmdConfig(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{})
	cx := e.context(o)
	if len(o.pos) == 0 {
		e.out("client  %s (%s), matched by %s\nfile    %s", cx.client.Slug, cx.conf.Get("name"), cx.rule, cx.client.ConfPath)
		for _, k := range confKeys {
			if v := cx.conf.vals[k]; v != "" && (v != confDefaults[k] || k == "name") {
				e.out("%-18s%s", k, v)
			}
		}
		for _, r := range cx.conf.Repos {
			e.out("%-18s%s", "repo "+r.Name, r.Value)
		}
		for _, k := range kindOrder {
			if v := cx.conf.Kinds[k]; v != nil {
				e.out("%-18s%s", "kind "+k, strings.Join(v, ", "))
			}
		}
		for _, k := range kindOrder {
			if v, ok := cx.conf.Fallbacks[k]; ok {
				e.out("%-18s%s", "fallback "+k, v)
			}
		}
		var links []string
		for k := range cx.conf.Links {
			links = append(links, k)
		}
		sort.Strings(links)
		for _, k := range links {
			e.out("%-18s%s", "link "+k, cx.conf.Links[k])
		}
		return 0
	}
	action, rest := o.pos[0], o.pos[1:]
	if len(rest) == 0 {
		fail("usage: myna config [get <key> [name] | set <key> [name] <value>]")
	}
	key, rest := rest[0], rest[1:]
	name := ""
	if contains(namedKeys, key) && len(rest) > 0 {
		name, rest = rest[0], rest[1:]
	}
	switch action {
	case "get":
		var v string
		ok := true
		switch key {
		case "repo":
			v, ok = cx.conf.repo(name)
		case "kind":
			v, ok = strings.Join(cx.conf.Kinds[name], ", "), cx.conf.Kinds[name] != nil
		case "fallback":
			v, ok = cx.conf.Fallbacks[name]
		case "link":
			v, ok = cx.conf.Links[name]
		default:
			v, ok = cx.conf.Get(key), contains(confKeys, key)
		}
		if !ok {
			fail("no setting %q", strings.TrimSpace(key+" "+name))
		}
		e.out("%s", v)
	case "set":
		if len(rest) == 0 || (contains(namedKeys, key) && name == "") {
			fail("usage: myna config set <key> [name] <value>")
		}
		e.out("saved: %s", setConf(cx.client, key, name, strings.Join(rest, " ")))
	default:
		fail("usage: myna config [get <key> [name] | set <key> [name] <value>]")
	}
	return 0
}

func cmdWhere(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{"--save": "save"})
	if slug := o.vals["save"]; slug != "" {
		c := loadClient(e.storeRoot(), slug)
		rules := list(c.Conf.Get("match"))
		r := "path:" + e.Cwd
		if e.Home != "" && strings.HasPrefix(e.Cwd, e.Home) {
			r = "path:~" + e.Cwd[len(e.Home):]
		}
		if contains(rules, r) {
			e.out("%s already has %s", slug, r)
			return 0
		}
		e.out("saved to %s: %s", slug, setConf(c, "match", "", strings.Join(append(rules, r), ", ")))
		return 0
	}
	cx := e.context(o)
	e.out("client  %s (%s)\nmatched %s\nstore   %s\nevents  %s", cx.client.Slug, cx.conf.Get("name"), cx.rule, e.storeRoot(), filepath.Join(cx.client.eventsDir(), e.machine()))
	if info := e.gitInfo(e.Cwd); info != nil {
		repo := info.Top
		if info.Remote != nil {
			repo = info.Remote.Owner + "/" + info.Remote.Name
		}
		if t := repoToken(info, cx.conf); t != "" {
			repo += fmt.Sprintf(", so a bare #123 becomes %s#123", t)
		}
		e.out("repo    %s", repo)
	}
	return 0
}

func cmdClients(e *Env, args []string) int {
	root := e.storeRoot()
	slugs := clientSlugs(root)
	if len(slugs) == 0 {
		e.out("no clients in %s yet. Create one with: myna init <slug>", root)
	}
	for _, s := range slugs {
		c := loadClient(root, s)
		m := ""
		if c.Conf.Get("match") != "" {
			m = "   match " + c.Conf.Get("match")
		}
		e.out("%-14s%s%s", s, c.Conf.Get("name"), m)
	}
	return 0
}

func cmdKinds(e *Env, args []string) int {
	o := parseFlags(args, map[string]string{})
	var conf *Conf
	func() {
		defer func() { _ = recover() }()
		conf = e.context(o).conf
	}()
	m := verbMap(conf)
	var verbs []string
	for v := range m {
		verbs = append(verbs, v)
	}
	sort.Slice(verbs, func(i, j int) bool { return verbIndex(verbs[i], conf) < verbIndex(verbs[j], conf) })
	extra := false
	for _, k := range kindOrder {
		var vs []string
		for _, v := range verbs {
			if m[v] == k {
				if contains(builtinVerbs[k], v) {
					vs = append(vs, v)
				} else {
					vs, extra = append(vs, v+"*"), true
				}
			}
		}
		e.out("%-11s%s", k, strings.Join(vs, ", "))
	}
	if extra {
		e.out("\n* added in client.conf")
	}
	return 0
}

// verbIndex keeps built-in verbs in their listed order, and added ones after them as written.
func verbIndex(v string, c *Conf) int {
	for _, k := range kindOrder {
		for i, b := range builtinVerbs[k] {
			if b == v {
				return i
			}
		}
	}
	if c != nil {
		for _, k := range kindOrder {
			for i, b := range c.Kinds[k] {
				if strings.ToLower(b) == v {
					return 100 + i
				}
			}
		}
	}
	return 1000
}

func cmdPath(e *Env, args []string) int {
	cx := e.context(parseFlags(args, map[string]string{}))
	e.out("%s", filepath.Join(cx.client.eventsDir(), e.machine()))
	return 0
}

func cmdSchema(e *Env, args []string) int { fmt.Fprint(e.Stdout, eventSchema); return 0 }

func cmdVersion(e *Env, args []string) int {
	v := Version
	if bi, ok := debug.ReadBuildInfo(); ok && v == "dev" && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		v = bi.Main.Version
	}
	e.out("myna %s", v)
	return 0
}

// cmdHook runs a Claude Code hook. session-start: when the session's folder belongs to a client,
// put the logging rule in context, as a CLAUDE.md line would. Silent everywhere else, and it
// never fails the session.
func cmdHook(e *Env, args []string) (code int) {
	if len(args) != 1 || args[0] != "session-start" {
		fail("usage: myna hook session-start")
	}
	var input struct {
		Cwd string `json:"cwd"`
	}
	if e.Stdin != nil {
		_ = json.NewDecoder(e.Stdin).Decode(&input)
	}
	if input.Cwd != "" {
		e.Cwd = input.Cwd
	}
	defer func() {
		if r := recover(); r != nil {
			if u, ok := r.(userError); ok && strings.Contains(string(u), "more than one client") {
				names := regexp.MustCompile(`\(([^)]*)\)`).FindStringSubmatch(string(u))
				e.out("This folder matches more than one client in myna (%s). Before logging work here, ask the user which client it is for, then use the myna log skill.", names[1])
			}
			code = 0
		}
	}()
	if len(clientSlugs(e.storeRoot())) == 0 {
		return 0
	}
	c, _ := e.resolveClient("")
	e.out("This folder is %s work: it belongs to the %q client in myna (%s), whose log backs invoices and status reports. "+
		"When you finish a meaningful piece of work in this session (a fix, a feature slice, a PR review, an investigation that reached a conclusion, a doc, "+
		"or a meeting the user mentions), log it with the myna log skill before ending that turn, without being asked, and tell the user in one line what you logged. "+
		"For invoices, brag docs and weekly updates, use the report skill.", c.Conf.Get("name"), c.Slug, e.storeRoot())
	return 0
}
