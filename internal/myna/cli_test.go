package myna

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// End to end: commands run in-process against a temp store and a temp git repo, with a clock
// that moves a minute per command so every event has its own time.

type harness struct {
	t                 *testing.T
	store, work, repo string
	home              string
	env               map[string]string
	tick              int
	exec              func(dir, name string, args ...string) (string, error)
}

type result struct {
	out, err string
	code     int
}

func tempDir(t *testing.T) string {
	d, _ := filepath.EvalSymlinks(t.TempDir())
	return d
}

func setup(t *testing.T) *harness {
	t.Helper()
	h := &harness{t: t, store: tempDir(t), work: tempDir(t), home: tempDir(t), env: map[string]string{}, exec: runCommand}
	h.repo = filepath.Join(h.work, "storefront")
	_ = os.Mkdir(h.repo, 0o755)
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "git@github.com:acme-co/storefront.git"}, {"config", "user.email", "dev@acme.com"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = h.repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	h.ok([]string{"init", "acme", "--name", "Acme"})
	for _, kv := range [][]string{{"tracker", "linear"}, {"linear-workspace", "acme"}, {"ticket-keys", "ABC"}, {"github-org", "acme-co"}, {"repo", "web", "storefront"}} {
		h.ok(append(append([]string{"config", "set"}, kv...), "--client", "acme"))
	}
	return h
}

type runOpts struct {
	cwd   string
	today string
	env   map[string]string
	stdin string
}

func (h *harness) run(args []string, opt ...runOpts) result {
	o := runOpts{}
	if len(opt) > 0 {
		o = opt[0]
	}
	if o.cwd == "" {
		o.cwd = h.repo
	}
	if o.today == "" {
		o.today = "2026-11-24"
	}
	h.tick++
	vars := map[string]string{
		"MYNA_HOME": h.store, "MYNA_MACHINE": "laptop", "MYNA_TODAY": o.today,
		"MYNA_NOW": time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC).Add(time.Duration(h.tick) * time.Minute).Format(time.RFC3339),
	}
	for k, v := range h.env {
		vars[k] = v
	}
	for k, v := range o.env {
		vars[k] = v
	}
	var out, errb bytes.Buffer
	e := &Env{Getenv: func(k string) string { return vars[k] }, Cwd: o.cwd, Stdin: strings.NewReader(o.stdin), Stdout: &out, Stderr: &errb, Home: h.home, Exec: h.exec}
	code := e.Main(args)
	return result{out.String(), errb.String(), code}
}

func (h *harness) ok(args []string, opt ...runOpts) result {
	h.t.Helper()
	r := h.run(args, opt...)
	if r.code != 0 {
		h.t.Fatalf("%s: exit %d\n%s%s", strings.Join(args, " "), r.code, r.err, r.out)
	}
	return r
}

func (h *harness) pretty() string { return h.ok([]string{"ls", "all", "--client", "acme"}).out }

func match(t *testing.T, got, pattern string) {
	t.Helper()
	if !regexp.MustCompile(pattern).MatchString(got) {
		t.Fatalf("want /%s/ in:\n%s", pattern, got)
	}
}

func eq(t *testing.T, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
}

func TestWhere(t *testing.T) {
	h := setup(t)
	r := h.run([]string{"where"})
	if r.code != 1 {
		t.Fatal("want exit 1 with no rule")
	}
	match(t, r.err, `no client matches .* where --save <slug>`)
	h.ok([]string{"where", "--save", "acme"}, runOpts{cwd: h.work})
	w := h.ok([]string{"where"}).out
	match(t, w, `client  acme \(Acme\)`)
	match(t, w, `matched match path:`)
	match(t, w, `a bare #123 becomes web#123`)

	h2 := setup(t)
	h2.ok([]string{"config", "set", "match", "github:acme-co", "--client", "acme"})
	match(t, h2.ok([]string{"where"}).out, `matched match github:acme-co`)
	if h2.run([]string{"where"}, runOpts{cwd: tempDir(t)}).code != 1 {
		t.Fatal("a folder outside every rule should not match")
	}
}

func TestAddBuildsDaysAndProjects(t *testing.T) {
	h := setup(t)
	h.ok([]string{"config", "set", "match", "github:acme-co", "--client", "acme"})
	h.ok([]string{"add", "merged order totals that include shipping", "ABC-123", "#45", "-p", "Checkout"})
	h.ok([]string{"add", "reviewed the date picker fix (ABC-118, #49)"}) // refs in a bracket at the end; project from the reviewed fallback
	h.ok([]string{"add", "built CSV export", "ABC-130", "api#51", "-p", "Checkout"})
	h.ok([]string{"add", "met for weekly planning, 2h", "-d", "2026-11-23"})
	eq(t, h.pretty(), `2026-11-23 8h
  Meetings
    met for weekly planning, 2h

2026-11-24 8h
  Checkout
    merged order totals that include shipping  ABC-123 web#45
    built CSV export  ABC-130 api#51
  Code review
    reviewed the date picker fix  ABC-118 web#49
`)
	// Every event is one strict line in this machine's file for the month it was written.
	b, err := os.ReadFile(filepath.Join(h.store, "acme", "events", "laptop", "2026-11.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 6 { // 4 adds, and the default hours for each of the 2 new days
		t.Fatalf("want 6 events, got %d:\n%s", len(lines), b)
	}
	for _, ln := range lines {
		if _, err := decodeEvent([]byte(ln)); err != nil {
			t.Fatalf("%s: %v", ln, err)
		}
	}
}

func TestAddRefusesWhatWouldBreakTheLog(t *testing.T) {
	h := setup(t)
	h.ok([]string{"config", "set", "match", "github:acme-co", "--client", "acme"})
	h.ok([]string{"add", "built CSV export", "ABC-130", "#51", "-p", "Checkout"})
	before := h.pretty()
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"add", "built CSV export tests", "#51", "-p", "Checkout"}, `already has an item for web#51 \(\w+\), so fold[\s\S]*myna amend \w+`},
		{[]string{"add", "chatted about exports", "-p", "Checkout"}, `"chatted" isn't a known verb`},
		{[]string{"add", "merged it", "-p", "Checkout"}, `a shipped item needs a PR or ticket ref`},
		{[]string{"add", "built it", "XYZ-1", "-p", "Checkout"}, `XYZ isn't one of the ticket keys`},
		{[]string{"add", "built it", "nonsense", "-p", "Checkout"}, `"nonsense" isn't a ref`},
		{[]string{"add", "investigated slow totals"}, `which project is this for`},
		{[]string{"add", "built it", "ABC-2", "-p", "Checkout", "-h", "2h"}, `hours on some items but not others`},
	}
	for _, c := range cases {
		r := h.run(c.args)
		if r.code != 1 {
			t.Fatalf("%v: want exit 1, got %d (%s)", c.args, r.code, r.out)
		}
		match(t, r.err, c.want)
	}
	eq(t, h.pretty(), before)
	outside := h.run([]string{"add", "built it", "#3", "-p", "X", "--client", "acme"}, runOpts{cwd: tempDir(t)})
	match(t, outside.err, `#3 needs its repo: run this inside the repo`)
}

func TestAmendRemoveAndHours(t *testing.T) {
	h := setup(t)
	h.ok([]string{"config", "set", "match", "github:acme-co", "--client", "acme"})
	h.ok([]string{"add", "built CSV export", "ABC-130", "#51", "-p", "Checkout"})
	noRule := h.run([]string{"amend", "#51", "built CSV export, with tests and QA evidence", "notion:export-qa"})
	match(t, noRule.err, `nothing written[\s\S]*no link rule for "notion:"`)
	h.ok([]string{"config", "set", "link", "notion", "https://www.notion.so/acme/{}"})
	h.ok([]string{"amend", "#51", "built CSV export, with tests and QA evidence", "notion:export-qa"})
	match(t, h.pretty(), `(?m)^    built CSV export, with tests and QA evidence  ABC-130 web#51 notion:export-qa$`)
	match(t, h.ok([]string{"check"}).out, `(?m)^ok`)
	h.ok([]string{"hours", "2026-11-24", "4h"})
	match(t, h.pretty(), `(?m)^2026-11-24 4h$`)
	match(t, h.run([]string{"amend", "#99", "built x"}).err, `no item on 2026-11-24 has web#99`)

	// By id, moving it to another project; then remove it.
	id := regexp.MustCompile(`\((\w+)\)`).FindStringSubmatch(h.ok([]string{"last"}).out)[1]
	h.ok([]string{"amend", id, "-p", "Exports"})
	match(t, h.pretty(), `  Exports\n    built CSV export`)
	match(t, h.ok([]string{"history", id}).out, `(?s)add .*amend .*amend .*project Exports`)
	h.ok([]string{"remove", id})
	eq(t, h.pretty(), "2026-11-24 4h\n")
}

func TestWeekendsAndInvoicedRanges(t *testing.T) {
	h := setup(t)
	h.ok([]string{"config", "set", "match", "github:acme-co", "--client", "acme"})
	sat := h.ok([]string{"add", "fixed the export timeout", "ABC-140", "-p", "Checkout", "-d", "2026-11-28"})
	match(t, sat.err, `2026-11-28 is a Saturday: ask whether it bills`)
	match(t, h.pretty(), `(?m)^2026-11-28$`) // no default hours on a weekend
	h.ok([]string{"config", "set", "invoiced", "2026-11-16..2026-11-30"})
	match(t, h.run([]string{"add", "built more", "ABC-141", "-p", "Checkout"}).err, `already invoiced`)

	h2 := setup(t)
	h2.ok([]string{"config", "set", "match", "github:acme-co", "--client", "acme"})
	h2.ok([]string{"add", "built export", "ABC-130", "-p", "Checkout"})
	match(t, h2.ok([]string{"close", "2026-11-16", "2026-11-30"}).out, `closed 2026-11-16..2026-11-30 \(8h\)`)
	match(t, h2.run([]string{"add", "built more", "ABC-141", "-p", "Checkout"}).err, `already invoiced; pass --force`)
	h2.ok([]string{"amend", "ABC-130", "built export, with tests", "--force"})
	match(t, h2.ok([]string{"check", "2026-11-16", "2026-11-30"}).out, `changed after 2026-11-16..2026-11-30 was invoiced`)
}

func TestImportReportsAndFormats(t *testing.T) {
	h := setup(t)
	text := filepath.Join(h.work, "2026-11.log")
	_ = os.WriteFile(text, []byte(`# Acme, 2026-11.

2026-11-24 8h
  Checkout
    merged totals with shipping  ABC-123 web#45
  Meetings
    met for weekly planning, 2h
    met for daily standup, 30m

2026-11-25 8h
  Checkout
    built export  ABC-130
`), 0o644)
	h.env["MYNA_CLIENT"] = "acme"
	match(t, h.ok([]string{"import", text}).out, `4 items over 2 days, and it prints back exactly as the file has it`)
	match(t, h.run([]string{"import", text}).err, `already has 2026-11-24, 2026-11-25, so importing .* would double them`)
	txt := h.ok([]string{"report", "2026-11-16", "2026-11-30", "--meetings", "collapse"}).out
	match(t, txt, `(?m)^- met for weekly planning and daily standup, 2\.5h$`)
	match(t, txt, `(?m)^Total: 16h over 2 days$`)
	kinds := h.ok([]string{"report", "all", "--group", "kind", "--meetings", "omit", "--format", "md"}).out
	match(t, kinds, `(?m)^## Shipped$`)
	if strings.Contains(kinds, "standup") {
		t.Fatal("omit should drop meetings")
	}
	out := filepath.Join(h.work, "r.html")
	match(t, h.ok([]string{"report", "all", "--out", out}).out, `wrote .*r\.html \(total 16h\)`)
	b, _ := os.ReadFile(out)
	match(t, string(b), `<a href="https://linear\.app/acme/issue/ABC-123">ABC-123</a>`)
	match(t, string(b), `color-scheme: light;`)
	match(t, h.ok([]string{"report", "all", "--format", "html", "--theme", "dark"}).out, `color-scheme: dark;`)
	match(t, h.run([]string{"report", "all", "--format", "html", "--theme", "sepia"}).err, `unknown theme "sepia" \(light, dark, auto\)`)
	match(t, h.run([]string{"config", "set", "theme", "sepia"}).err, `theme must be light, dark or auto`)
	h.ok([]string{"config", "set", "theme", "dark"})
	match(t, h.ok([]string{"report", "all", "--format", "html"}).out, `color-scheme: dark;`)
	match(t, h.ok([]string{"report", "all", "--format", "html", "--theme", "light"}).out, `color-scheme: light;`)
	h.ok([]string{"config", "set", "theme", ""})
	eq(t, h.ok([]string{"ls", "2026-11-25"}).out, "2026-11-25 8h\n  Checkout\n    built export  ABC-130\n")
	if h.run([]string{"report", "2026-12-01", "2026-12-31"}).code != 1 {
		t.Fatal("an empty range should fail")
	}
	var days []map[string]any
	if err := json.Unmarshal([]byte(h.ok([]string{"ls", "all", "--style", "json"}).out), &days); err != nil || len(days) != 2 {
		t.Fatalf("ls --style json: %v %v", err, days)
	}
	match(t, h.ok([]string{"ls", "2026-11-25", "--style", "short"}).out, `^2026-11-25  \w{8}  Checkout · built export  ABC-130\n$`)
}

func TestConfigSetKeepsCommentsAndRefusesBadValues(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	h.ok([]string{"config", "set", "period", "monthly"})
	conf, _ := os.ReadFile(filepath.Join(h.store, "acme", "client.conf"))
	match(t, string(conf), `(?m)^period = monthly     # semi-monthly \| monthly`)
	match(t, h.run([]string{"config", "set", "kind", "chats", "talked"}).err, `"chats" isn't a kind`)
	match(t, h.run([]string{"config", "set", "link", "figma", "https://figma.com/"}).err, `needs a URL with \{\}`)
	h.ok([]string{"config", "set", "kind", "met", "groomed, synced"})
	match(t, h.ok([]string{"kinds"}).out, `(?m)^met +met, .*groomed\*, synced\*$`)
	eq(t, strings.TrimSpace(h.ok([]string{"config", "get", "repo", "web"}).out), "storefront")
}

func TestSessionStartHook(t *testing.T) {
	h := setup(t)
	say := func(cwd, store string) string {
		return h.ok([]string{"hook", "session-start"}, runOpts{stdin: fmt.Sprintf(`{"cwd":%q}`, cwd), env: map[string]string{"MYNA_HOME": store}}).out
	}
	eq(t, say(h.repo, tempDir(t)), "") // empty store
	eq(t, say(h.repo, h.store), "")    // no rule matches yet
	h.ok([]string{"where", "--save", "acme"}, runOpts{cwd: h.work})
	match(t, say(h.repo, h.store), `This folder is Acme work: it belongs to the "acme" client in myna[\s\S]*myna log skill`)
	eq(t, say(tempDir(t), h.store), "")
	h.ok([]string{"init", "other"})
	h.ok([]string{"config", "set", "match", "path:" + h.work, "--client", "other"})
	match(t, say(h.repo, h.store), `matches more than one client in myna \(acme, other\)`)
	eq(t, h.ok([]string{"hook", "session-start"}, runOpts{stdin: "not json", cwd: tempDir(t)}).out, "")
}

func TestProjectsByRef(t *testing.T) {
	h := setup(t)
	h.ok([]string{"config", "set", "match", "github:acme-co", "--client", "acme"})
	h.ok([]string{"add", "built CSV export", "ABC-130", "#51", "-p", "Checkout", "-d", "2026-11-20"})
	match(t, h.ok([]string{"projects", "--ref", "ABC-130"}).out, `(?m)^Checkout  \(1 item, last 2026-11-20\)$`)
	match(t, h.ok([]string{"projects", "--ref", "acme-co/storefront#51"}).out, `(?m)^Checkout`) // any spelling of the PR
	match(t, h.run([]string{"projects", "--ref", "ABC-999"}).err, `no item carries ABC-999`)
}

func TestTodayAndLast(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	mon := runOpts{today: "2026-11-30"}
	eq(t, h.ok([]string{"today"}, mon).out, "nothing logged for today (Monday 2026-11-30) yet\n")
	eq(t, h.ok([]string{"last"}, mon).out, "nothing logged yet\n")
	h.ok([]string{"add", "built export", "ABC-130", "-p", "Checkout", "-d", "2026-11-27"}, mon)
	h.ok([]string{"add", "built totals", "ABC-132", "-p", "Checkout"}, mon)
	h.ok([]string{"add", "wrote the spec", "ABC-140", "-p", "Docs"}, mon)
	h.ok([]string{"add", "built import", "ABC-131", "-p", "Checkout"}, mon) // lands above Docs
	eq(t, h.ok([]string{"today"}, mon).out, "2026-11-30 8h\n  Checkout\n    built totals  ABC-132\n    built import  ABC-131\n  Docs\n    wrote the spec  ABC-140\n")
	match(t, h.ok([]string{"last"}, mon).out, `^2026-11-30 Monday, Checkout \(\w+\)\n  built import  ABC-131\n$`)
	h.ok([]string{"amend", "ABC-130", "built CSV export", "-d", "2026-11-27"}, mon)
	var last Item
	_ = json.Unmarshal([]byte(h.ok([]string{"last", "--json"}, mon).out), &last)
	if last.Day != "2026-11-27" || last.Text != "built CSV export" {
		t.Fatalf("last after an amend: %+v", last)
	}
}

func TestMergeTwoMachines(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	h.ok([]string{"add", "built export", "ABC-130", "-p", "Checkout"})

	// A second store, as another machine would have it after syncing nothing.
	other := tempDir(t)
	_ = os.MkdirAll(filepath.Join(other, "acme"), 0o755)
	conf, _ := os.ReadFile(filepath.Join(h.store, "acme", "client.conf"))
	_ = os.WriteFile(filepath.Join(other, "acme", "client.conf"), conf, 0o644)
	desk := map[string]string{"MYNA_HOME": other, "MYNA_MACHINE": "desk"}
	match(t, h.ok([]string{"merge", h.store}, runOpts{env: desk}).out, `merged 2 events into acme \(0 already here\)`)
	h.ok([]string{"add", "wrote the export spec", "ABC-131", "-p", "Checkout"}, runOpts{env: desk})
	h.ok([]string{"amend", "ABC-130", "built export, from the desk"}, runOpts{env: desk})
	h.ok([]string{"amend", "ABC-130", "built export, from the laptop"})

	match(t, h.ok([]string{"merge", other}).out, `merged 2 events into acme \(2 already here\)`)
	match(t, h.ok([]string{"merge", other}).out, `merged 0 events into acme \(4 already here\)`)
	eq(t, h.pretty(), "2026-11-24 8h\n  Checkout\n    built export, from the laptop  ABC-130\n    wrote the export spec  ABC-131\n")
	match(t, h.ok([]string{"check"}).out, `changed on two machines at once \(desk at 2026-11-24 \d\d:\d\d, laptop at`)
	h.ok([]string{"amend", "ABC-130", "built export"})
	eq(t, h.ok([]string{"check"}).out, "ok\n")
	if _, err := os.Stat(filepath.Join(h.store, "acme", "events", "desk", "2026-11.jsonl")); err != nil {
		t.Fatal("merged events should keep their machine's folder")
	}
}

func TestBadLinesAreErrors(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	h.ok([]string{"add", "built export", "ABC-130", "-p", "Checkout"})
	f := filepath.Join(h.store, "acme", "events", "laptop", "2026-11.jsonl")
	fh, _ := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0o644)
	_, _ = fh.WriteString(`{"id":"zz11","at":"2026-11-24T12:00:00Z","op":"add","day":"2026-11-24","project":"Checkout","text":"built x","refs":["ABC-1"],"colour":"red"}` + "\n")
	_, _ = fh.WriteString(`{"id":"zz12","at":"2026-11-24T12:00:00Z","op":"amend","target":"nope","text":"built y"}` + "\n")
	fh.Close()
	r := h.run([]string{"check"})
	if r.code != 1 {
		t.Fatalf("want exit 1:\n%s", r.out)
	}
	match(t, r.out, `2026-11\.jsonl:\d+: not an event: unknown field "colour"`)
	match(t, r.out, `amend of nope, but no item has that id`)
	// Errors already in the log don't block new writes.
	h.ok([]string{"add", "built more", "ABC-131", "-p", "Checkout"})
}

func TestSuggestWriteDrafts(t *testing.T) {
	h := setup(t)
	h.exec = fakeGH("me")
	h.env["MYNA_CLIENT"] = "acme"
	h.ok([]string{"add", "built CSV export", "ABC-130", "web#51", "-p", "Checkout"})
	h.ok([]string{"add", "built the totals fix", "ABC-140", "-p", "Checkout"})
	h.ok([]string{"add", "reviewed the picker fix", "ABC-118", "web#49"})
	r := [][]string{{"suggest", "2026-11-16", "2026-11-30", "--write"}}

	out := h.ok(r[0]).out
	// The review of #60 has a project (the review fallback), so it becomes a draft ...
	match(t, out, `^Wrote 1 draft for Acme, 2026-11-16 to 2026-11-30`)
	match(t, out, `(?m)^  2026-11-25  (\w+)  Code review · reviewed search  ABC-150 web#60$`)
	// ... while amends and adds without a project stay as commands.
	match(t, out, `Still to do by hand:[\s\S]*myna amend web#51 "built and merged CSV export"`)
	match(t, out, `myna add "merged bump deps" web#53 -p "<the ticket's project>"`)
	draft := regexp.MustCompile(`2026-11-25  (\w+)  Code review`).FindStringSubmatch(out)[1]

	// Drafts show as drafts, set no hours, and count in reports and check.
	match(t, h.ok([]string{"ls", "all", "--drafts"}).out, `^2026-11-25  `+draft+`  Code review · reviewed search  ABC-150 web#60 \(draft\)\n$`)
	match(t, h.pretty(), `(?m)^2026-11-25$`)
	match(t, h.ok([]string{"check", "all"}).out, draft+` "reviewed search" is a draft; confirm it`)
	match(t, h.ok([]string{"report", "all"}).err, `1 draft not confirmed yet`)

	// Running it again writes nothing new: the draft covers the review.
	match(t, h.ok(r[0]).out, `^Suggestions for Acme`)

	// Reword and confirm: the day gets its default hours now that it has a real item.
	h.ok([]string{"amend", draft, "reviewed the product search page"})
	match(t, h.ok([]string{"confirm", draft}).out, `confirmed `+draft+` on 2026-11-25 \(Code review\)`)
	match(t, h.pretty(), `(?m)^2026-11-25 8h\n  Code review\n    reviewed the product search page  ABC-150 web#60$`)
	eq(t, h.ok([]string{"confirm", "--all", "all"}).out, "no drafts to confirm\n")
}

func TestRemovedDraftsAreNotSuggestedAgain(t *testing.T) {
	h := setup(t)
	h.exec = fakeGH("me")
	h.env["MYNA_CLIENT"] = "acme"
	h.ok([]string{"add", "reviewed the picker fix", "ABC-118", "web#49"})
	out := h.ok([]string{"suggest", "2026-11-16", "2026-11-30", "--write"}).out
	draft := regexp.MustCompile(`2026-11-25  (\w+)  Code review`).FindStringSubmatch(out)[1]
	h.ok([]string{"remove", draft})
	again := h.ok([]string{"suggest", "2026-11-16", "2026-11-30"}).out
	if strings.Contains(again, "web#60") {
		t.Fatalf("a removed draft came back:\n%s", again)
	}
	match(t, again, `Left out 1 suggestion whose drafts were removed before`)
	eq(t, h.pretty(), "2026-11-24 8h\n  Code review\n    reviewed the picker fix  ABC-118 web#49\n")
}

func TestSources(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	list := h.ok([]string{"sources"}).out
	match(t, list, `(?s)Sources for Acme \(sources = github, linear\):\n  github .*\n  linear .*Also available.*calendar.*notion`)
	match(t, h.ok([]string{"sources", "show", "calendar"}).out, `^<!-- source calendar, from built into myna -->\n---\ndescription: meetings`)

	// A new source starts from a template in the client's folder and is switched on.
	match(t, h.ok([]string{"sources", "new", "timeclock"}).out, `created .*acme/sources/timeclock\.md\nsaved: sources = github, linear, timeclock`)
	match(t, h.ok([]string{"sources", "show", "timeclock"}).out, `--source timeclock:<id>`)
	// The store's copy of a built-in replaces it for every client; the client's replaces that.
	_ = os.MkdirAll(filepath.Join(h.store, "sources"), 0o755)
	_ = os.WriteFile(filepath.Join(h.store, "sources", "calendar.md"), []byte("---\ndescription: our calendar\n---\nours"), 0o644)
	match(t, h.ok([]string{"sources"}).out, `calendar +store +our calendar`)
	match(t, h.run([]string{"sources", "show", "nope"}).err, `no source "nope"`)
	h.ok([]string{"config", "set", "sources", "github, gone"})
	match(t, h.ok([]string{"sources"}).err, `sources names "gone", but there's no such source`)
}

func TestSourceKeysKeepDraftsFromRepeating(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	add := []string{"add", "met for weekly planning, 1h", "-d", "2026-11-24", "--draft", "--source", "calendar:evt-1"}
	out := h.ok(add).out
	match(t, out, `^added draft (\w+) to 2026-11-24 \(met, Meetings\)`)
	id := regexp.MustCompile(`draft (\w+)`).FindStringSubmatch(out)[1]
	match(t, h.ok(add).out, `^skipped calendar:evt-1: already logged as `+id)
	h.ok([]string{"remove", id})
	match(t, h.ok(add).out, `^skipped calendar:evt-1: it was logged as `+id+` and removed, so it stays out`)
	eq(t, h.pretty(), "") // nothing left, and the draft set no hours
	var evs []Event
	for _, ln := range strings.Split(strings.TrimSpace(h.ok([]string{"ls", "all", "--style", "events"}).out), "\n") {
		if ln != "" {
			var ev Event
			_ = json.Unmarshal([]byte(ln), &ev)
			evs = append(evs, ev)
		}
	}
	if len(evs) != 0 {
		t.Fatalf("removed items aren't in the events view of the log: %v", evs)
	}
	match(t, h.run([]string{"add", "met x", "--source", "has space"}).err, `--source takes one word`)
}

func TestStoreDefaultsToHomeMyna(t *testing.T) {
	home := tempDir(t)
	e := &Env{Getenv: func(string) string { return "" }, Home: home}
	eq(t, e.storeRoot(), filepath.Join(home, "myna"))
}

func TestPRItemsPerPeriod(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	h.ok([]string{"add", "built CSV export", "ABC-130", "web#51", "-p", "Checkout", "-d", "2026-11-24"})
	later := regexp.MustCompile(`added (\w+)`).FindStringSubmatch(h.ok([]string{"add", "merged CSV export", "web#51", "-p", "Checkout", "-d", "2026-11-25"}).out)[1]
	h.ok([]string{"add", "reviewed the picker fix", "web#49", "-d", "2026-11-24"})
	h.ok([]string{"add", "reviewed the picker fix again", "web#49", "-d", "2026-11-25"})
	h.ok([]string{"add", "built search", "web#60", "-p", "Checkout", "-d", "2026-11-13"})
	h.ok([]string{"add", "merged search", "web#60", "-p", "Checkout", "-d", "2026-11-17"})
	// By default (pr-items = day) a PR gets an item each day it's worked on.
	eq(t, h.ok([]string{"check", "all"}).out, "ok\n")

	match(t, h.run([]string{"config", "set", "pr-items", "weekly"}).err, `pr-items must be day or period`)
	h.ok([]string{"config", "set", "pr-items", "period"})
	out := h.ok([]string{"check", "all"}).out
	match(t, out, `warning: web#51 has items on 2 days: 2026-11-24 \w+ "built CSV export", 2026-11-25 `+later+` "merged CSV export"\. If it's the same work, fold it into one item \(myna amend, then myna remove the rest\); if it's different work, tag the later item: myna amend `+later+` --tag followup`)
	// Reviews are a round each, and a PR in two billing periods is fine.
	if strings.Contains(out, "web#49") || strings.Contains(out, "web#60") {
		t.Fatalf("reviews and PRs in different periods don't count:\n%s", out)
	}

	// add points more work on the PR this period at its item, unless it's different work.
	r := h.run([]string{"add", "fixed the CSV export encoding", "web#51", "-p", "Checkout", "-d", "2026-11-26"})
	if r.code != 1 {
		t.Fatalf("want a refusal, got %d: %s", r.code, r.out)
	}
	match(t, r.err, `web#51 already has an item this billing period, on 2026-11-24 \((\w+)\), so fold the new work into it:\n  built CSV export  ABC-130 web#51\n  myna amend \w+ "<the whole item, reworded>"\nIf this is different work, such as a rework after review, add it with --tag followup`)
	h.ok([]string{"add", "fixed the CSV export encoding", "web#51", "-p", "Checkout", "-d", "2026-11-26", "--tag", "followup"})
	h.ok([]string{"add", "reviewed the picker fix once more", "web#49", "-d", "2026-11-26"})
	h.ok([]string{"add", "built search filters", "web#60", "-p", "Checkout", "-d", "2026-10-30"}) // another period

	h.ok([]string{"amend", later, "--tag", "followup"})
	match(t, h.ok([]string{"history", later}).out, `amend .*tags followup`)
	eq(t, h.ok([]string{"check", "all"}).out, "ok\n")
}

func TestCheckWarnsAboutABilledDayWithNoItems(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	h.ok([]string{"hours", "2026-11-26", "8h"})
	match(t, h.ok([]string{"check", "all"}).out, `warning: 2026-11-26 bills 8h but has no items`)
	h.ok([]string{"hours", "2026-11-26", "0h"})
	eq(t, h.ok([]string{"check", "all"}).out, "ok\n")
}

func TestAmendMovesAnItemToAnotherDay(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	id := regexp.MustCompile(`added (\w+)`).FindStringSubmatch(h.ok([]string{"add", "built CSV export", "web#51", "-p", "Checkout", "-d", "2026-11-24"}).out)[1]
	h.ok([]string{"add", "built search", "web#60", "-p", "Checkout", "-d", "2026-11-23"})

	r := h.ok([]string{"amend", id, "--move", "2026-11-25"})
	match(t, r.out, `^moved `+id+` from 2026-11-24 to 2026-11-25 \(Checkout\)`)
	match(t, r.err, `2026-11-24 still bills 8h but has no items now`)
	// The new weekday gets the default hours; the item keeps its id and history.
	eq(t, h.pretty(), "2026-11-23 8h\n  Checkout\n    built search  web#60\n\n2026-11-24 8h\n\n2026-11-25 8h\n  Checkout\n    built CSV export  web#51\n")
	match(t, h.ok([]string{"history", id}).out, `(?s)add .*amend .*day 2026-11-25`)

	// A move that would break the log, or touch an invoiced day, writes nothing.
	h.ok([]string{"add", "fixed the CSV export", "web#51", "-p", "Checkout", "-d", "2026-11-23"})
	match(t, h.run([]string{"amend", id, "--move", "2026-11-23"}).err, `nothing written[\s\S]*web#51 already has an item that day`)
	h.ok([]string{"config", "set", "invoiced", "2026-11-26..2026-11-26"})
	match(t, h.run([]string{"amend", id, "--move", "2026-11-26"}).err, `2026-11-26 is already invoiced`)
	match(t, h.ok([]string{"amend", id, "--move", "2026-11-28"}).err, `2026-11-28 is a Saturday: ask whether it bills`)
}

func TestAmendClearsFields(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	id := regexp.MustCompile(`added (\w+)`).FindStringSubmatch(h.ok([]string{"add", "built CSV export", "ABC-130", "web#51", "-p", "Checkout", "--tag", "x"}).out)[1]
	// Refs given with --clear refs replace the old ones; without it they add to them.
	h.ok([]string{"amend", id, "built CSV export", "web#52", "--clear", "refs"})
	match(t, h.pretty(), `(?m)^    built CSV export  web#52$`)
	h.ok([]string{"amend", id, "--clear", "tags"})
	match(t, h.ok([]string{"history", id}).out, `amend .*cleared tags`)
	match(t, h.run([]string{"amend", id, "--clear", "text"}).err, `--clear takes hours, refs, tags, not "text"`)
	match(t, h.run([]string{"amend", id, "--clear", "hours", "-h", "2h"}).err, `--clear hours and -h disagree`)
	eq(t, h.ok([]string{"amend", id, "--clear", "hours"}).out, id+" already says that; nothing written\n")
}

func TestHoursFlatUndoesASplitDay(t *testing.T) {
	h := setup(t)
	h.env["MYNA_CLIENT"] = "acme"
	a := regexp.MustCompile(`added (\w+)`).FindStringSubmatch(h.ok([]string{"add", "built CSV export", "ABC-1", "-p", "Checkout", "-h", "3h"}).out)[1]
	h.ok([]string{"add", "built search", "ABC-2", "-p", "Checkout", "-h", "5h"})
	// One item at a time can't work: a half-split day breaks the log.
	match(t, h.run([]string{"amend", a, "--clear", "hours"}).err, `nothing written[\s\S]*hours on some items but not others`)
	match(t, h.run([]string{"hours", "2026-11-24", "6h"}).err, `2026-11-24 is split: its items have their own hours, 8h in all\. Pass --flat`)
	eq(t, h.ok([]string{"hours", "2026-11-24", "6h", "--flat"}).out, "2026-11-24 bills 6h, and its 2 items no longer have their own hours\n")
	eq(t, h.pretty(), "2026-11-24 6h\n  Checkout\n    built CSV export  ABC-1\n    built search  ABC-2\n")
	eq(t, h.ok([]string{"check"}).out, "ok\n")
}
