package myna

import (
	"regexp"
	"strings"
	"testing"
)

const renderConf = `name = Acme
tracker = linear
linear-workspace = acme
ticket-keys = ABC
github-org = acme-co
repo web = acme-co/storefront   # alias
link notion = https://www.notion.so/acme/{}
kind met = groomed
fallback met = Rituals
`

const renderLog = `# Acme, 2026-11

2026-11-24 8h
  Checkout
    merged order totals that include shipping, with QA evidence  ABC-123 web#45
    built CSV export  ABC-130 api#51
  Code review
    reviewed the date picker timezone fix  ABC-118 web#49

2026-11-25
  Checkout
    5h merged CSV export  ABC-130 api#51
    3h wrote the export spec  ABC-140 notion:Export-spec-1a2b

2026-11-30 8h
  Checkout
    built retry on failed exports  ABC-131 api#52
  Rituals
    met for weekly planning, 2h
    met for daily standup, 30m
    groomed the backlog
`

// daysFrom builds replayed Days from the text form, the shortest way to write a fixture.
func daysFrom(t *testing.T, text string) []*Day {
	t.Helper()
	parsed, errs := parseText(text, "test.log")
	if len(errs) > 0 {
		t.Fatalf("fixture: %v", errs)
	}
	var items []*Item
	hours := map[string]*float64{}
	for _, d := range parsed {
		if d.hours != nil {
			hours[d.date] = d.hours
		}
		for _, p := range d.projects {
			for _, it := range p.items {
				items = append(items, &Item{ID: newID(), Day: d.date, Project: p.name, Text: it.text, Refs: nonNil(it.refs), Hours: it.hours, seq: len(items)})
			}
		}
	}
	return buildDays(items, hours)
}

func testConf(t *testing.T) *Conf {
	t.Helper()
	c, probs := parseConf(renderConf, "client.conf")
	if len(probs) > 0 {
		t.Fatalf("conf: %v", probs)
	}
	return c
}

func mustMatch(t *testing.T, s, re string) {
	t.Helper()
	if !regexp.MustCompile(re).MatchString(s) {
		t.Errorf("no match for %s in:\n%s", re, s)
	}
}

var nov = [2]string{"2026-11-16", "2026-11-30"}

func TestReportByDayAndProject(t *testing.T) {
	c := testConf(t)
	m := buildModel(daysFrom(t, renderLog), c, nov, "")
	if m.Total != 24 || !m.Complete {
		t.Fatalf("total %v complete %v", m.Total, m.Complete)
	}
	if m.Title != "Acme work log, 16–30 November 2026" {
		t.Errorf("title %q", m.Title)
	}
	txt := toTxt(m, renderOpts{})
	mustMatch(t, txt, `(?m)^Tue 24 Nov – 8h$`)
	mustMatch(t, txt, `(?m)^- merged order totals that include shipping, with QA evidence \(ABC-123, web#45\)$`)
	mustMatch(t, txt, `(?m)^- wrote the export spec \(ABC-140, notion:Export-spec-1a2b\)$`)
	mustMatch(t, txt, `(?m)^Total: 24h over 3 days$`)
	md := toMd(m, renderOpts{})
	mustMatch(t, md, `\[web#45\]\(https://github\.com/acme-co/storefront/pull/45\)`)
	mustMatch(t, md, `\[Notion\]\(https://www\.notion\.so/acme/Export-spec-1a2b\)`)
	mustMatch(t, md, `- 5h · merged CSV export`)
	mustMatch(t, toHtml(m, renderOpts{}), `<a href="https://linear\.app/acme/issue/ABC-123">ABC-123</a>`)
	csv := strings.Split(strings.TrimSpace(toCsv(m, renderOpts{})), "\n")
	if csv[0] != "date,day_hours,project,kind,item,item_hours,refs,links" {
		t.Errorf("csv header %q", csv[0])
	}
	want := `2026-11-24,8,Checkout,shipped,"merged order totals that include shipping, with QA evidence",,ABC-123 web#45,https://linear.app/acme/issue/ABC-123 https://github.com/acme-co/storefront/pull/45`
	if csv[1] != want {
		t.Errorf("csv row\n got %s\nwant %s", csv[1], want)
	}
	j := toJson(m, renderOpts{})
	mustMatch(t, j, `"unknownDays": \[\]`)
	mustMatch(t, j, `"total": 24`)
}

func TestMeetingsListCollapseOmit(t *testing.T) {
	c := testConf(t)
	days := daysFrom(t, renderLog)
	day := [2]string{"2026-11-30", "2026-11-30"}
	rituals := func(mode string) *ModelProject {
		for _, p := range buildModel(days, c, day, mode).Days[0].Projects {
			if p.Name == "Rituals" {
				return p
			}
		}
		return nil
	}
	if n := len(rituals("list").Items); n != 3 {
		t.Errorf("list: %d items", n)
	}
	collapsed := rituals("collapse").Items
	if len(collapsed) != 1 || collapsed[0].Text != "met for weekly planning, 2h; met for daily standup, 30m; groomed the backlog" {
		t.Errorf("collapse: %+v", collapsed)
	}
	metOnly := buildModel(daysFrom(t, "2026-11-30 8h\n  Rituals\n    met for weekly planning, 2h\n    met for daily standup, 30m\n"), c, day, "collapse").Days[0].Projects[0].Items
	if metOnly[0].Text != "met for weekly planning and daily standup, 2.5h" {
		t.Errorf("met only: %q", metOnly[0].Text)
	}
	if rituals("omit") != nil {
		t.Error("omit: the project had only meetings, so it should go")
	}
	if total := buildModel(days, c, day, "omit").Total; total != 8 {
		t.Errorf("omit still bills: %v", total)
	}
}

func TestReportByKind(t *testing.T) {
	c := testConf(t)
	m := buildModel(daysFrom(t, renderLog), c, nov, "omit")
	var got []string
	for _, s := range m.ByKind {
		got = append(got, s.Title+" "+strings.Repeat("|", len(s.Items)))
	}
	if strings.Join(got, ",") != "Shipped ||,Built ||,Reviewed |,Wrote |" {
		t.Errorf("by kind: %v", got)
	}
	k := renderOpts{group: "kind"}
	mustMatch(t, toTxt(m, k), `(?m)^Shipped\n- 24 Nov · Checkout · merged order totals`)
	mustMatch(t, toMd(m, k), `(?m)^## Wrote\n\n- \*\*25 Nov\*\* · Checkout · wrote the export spec \(\[ABC-140\]`)
	mustMatch(t, toHtml(m, k), `<span>Reviewed</span><span class="count">1</span>`)
}

func TestHtmlTheme(t *testing.T) {
	m := buildModel(daysFrom(t, renderLog), testConf(t), nov, "")
	light := toHtml(m, renderOpts{})
	mustMatch(t, light, `:root \{ color-scheme: light; --bg: #fff;`)
	dark := toHtml(m, renderOpts{theme: "dark"})
	mustMatch(t, dark, `:root \{ color-scheme: dark; --bg: #151518;`)
	auto := toHtml(m, renderOpts{theme: "auto"})
	mustMatch(t, auto, `:root \{ color-scheme: light dark; --bg: #fff;.*\n  @media \(prefers-color-scheme: dark\) \{ :root \{ --bg: #151518;`)
	for name, page := range map[string]string{"light": light, "dark": dark} {
		if strings.Contains(page, "prefers-color-scheme") {
			t.Errorf("%s theme should not follow the system setting", name)
		}
	}
	// Printing is light whatever the theme.
	mustMatch(t, dark, `@media print \{\n    :root \{ color-scheme: light; --bg: #fff;`)
}

func TestReportUnknownHoursIncomplete(t *testing.T) {
	m := buildModel(daysFrom(t, "2026-11-24\n  X\n    built it  web#1\n"), testConf(t), [2]string{"2026-11-24", "2026-11-24"}, "")
	if m.Complete {
		t.Fatal("should be incomplete")
	}
	mustMatch(t, toTxt(m, renderOpts{}), `incomplete: no hours yet for 2026-11-24`)
}

func TestReportByKindCounts(t *testing.T) {
	c := testConf(t)
	m := buildModel(daysFrom(t, renderLog), c, nov, "omit")
	k := renderOpts{group: "kind"}
	mustMatch(t, toTxt(m, k), `\n6 items over 3 days\n$`)
	mustMatch(t, toMd(m, k), `(?m)^\*\*6 items over 3 days\*\*$`)
	mustMatch(t, toHtml(m, k), `<p class="total"><strong>6 items over 3 days</strong></p>`)
	if strings.Contains(toMd(m, k), "Total:") {
		t.Error("by-kind md should not total hours")
	}
	mustMatch(t, toMd(m, renderOpts{}), `\*\*Total: 24h over 3 days\*\*`)
}

func TestReportDrafts(t *testing.T) {
	c := testConf(t)
	days := daysFrom(t, renderLog)
	days[0].Projects[0].Items[0].Draft = true
	m := buildModel(days, c, nov, "")
	if m.Drafts != 1 {
		t.Fatalf("drafts %d", m.Drafts)
	}
	mustMatch(t, toTxt(m, renderOpts{}), `(?m)^Total: 24h over 3 days\nIncludes 1 draft item not yet confirmed\.$`)
	mustMatch(t, toMd(m, renderOpts{}), `Includes 1 draft item not yet confirmed\.`)
	mustMatch(t, toHtml(m, renderOpts{}), `Includes 1 draft item not yet confirmed\.`)
	mustMatch(t, toJson(m, renderOpts{}), `"draft": true`)
}
