package myna

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Reports (SPEC.md section 5): one model for a client and range, rendered to txt, md, html,
// csv and json, so every format says the same thing.

type ModelItem struct {
	ID        string   `json:"id,omitempty"`
	Text      string   `json:"text"`
	Kind      string   `json:"kind"`
	Hours     *float64 `json:"hours"`
	Refs      []Ref    `json:"refs"`
	Draft     bool     `json:"draft,omitempty"`
	Collapsed int      `json:"collapsed,omitempty"`
	// Set only in by-kind sections.
	Date      string `json:"date,omitempty"`
	DateLabel string `json:"dateLabel,omitempty"`
	Project   string `json:"project,omitempty"`
}

type ModelProject struct {
	Name  string       `json:"name"`
	Hours *float64     `json:"hours"`
	Items []*ModelItem `json:"items"`
}

type ModelDay struct {
	Date     string          `json:"date"`
	Label    string          `json:"label"`
	Hours    *float64        `json:"hours"`
	Projects []*ModelProject `json:"projects"`
}

type KindSection struct {
	Kind  string       `json:"kind"`
	Title string       `json:"title"`
	Items []*ModelItem `json:"items"`
}

type Model struct {
	Client      string         `json:"client"`
	From        string         `json:"from"`
	To          string         `json:"to"`
	Title       string         `json:"title"`
	Meetings    string         `json:"meetings"`
	Days        []*ModelDay    `json:"days"`
	ByKind      []*KindSection `json:"byKind"`
	Total       float64        `json:"total"`
	Complete    bool           `json:"complete"`
	UnknownDays []string       `json:"unknownDays"`
	Drafts      int            `json:"drafts"`
}

type renderOpts struct{ layout, group, theme string }

// ---- meetings: list, collapse or omit the "met" items of each project on each day ----

var durationTailRe = regexp.MustCompile(`,\s*(\d+(?:\.\d+)?h(?:\d+m)?|\d+m)$`)
var metPrefixRe = regexp.MustCompile(`(?i)^met\s+(?:for\s+|with\s+)?`)

func joinAnd(xs []string) string {
	if len(xs) < 2 {
		return strings.Join(xs, "")
	}
	return strings.Join(xs[:len(xs)-1], ", ") + " and " + xs[len(xs)-1]
}

func sumHours(items []*ModelItem) *float64 {
	if len(items) == 0 || !all(items, func(it *ModelItem) bool { return it.Hours != nil }) {
		return nil
	}
	s := 0.0
	for _, it := range items {
		s += *it.Hours
	}
	return &s
}

// collapseMeetings turns "met for daily standup, 30m" + "met for weekly planning, 2h" into
// "met for daily standup and weekly planning, 2.5h". A mix of verbs is listed as written.
func collapseMeetings(items []*ModelItem) *ModelItem {
	var texts []string
	for _, it := range items {
		texts = append(texts, it.Text)
	}
	text := strings.Join(texts, "; ")
	if all(items, func(it *ModelItem) bool { return firstWord(it.Text) == "met" }) {
		var subjects []string
		total, known := 0.0, true
		for _, it := range items {
			if m := durationTailRe.FindStringSubmatch(it.Text); m != nil {
				h, _ := parseHours(m[1])
				total += h
			} else {
				known = false
			}
			subjects = append(subjects, metPrefixRe.ReplaceAllString(durationTailRe.ReplaceAllString(it.Text, ""), ""))
		}
		text = "met for " + joinAnd(subjects)
		if known {
			text += ", " + formatHours(total)
		}
	}
	refs := []Ref{}
	seen := map[string]bool{}
	for _, it := range items {
		for _, r := range it.Refs {
			if !seen[r.Ref] {
				seen[r.Ref] = true
				refs = append(refs, r)
			}
		}
	}
	return &ModelItem{Text: text, Kind: "met", Hours: sumHours(items), Refs: refs, Collapsed: len(items)}
}

func applyMeetings(items []*ModelItem, mode string) []*ModelItem {
	switch mode {
	case "omit":
		out := []*ModelItem{}
		for _, it := range items {
			if it.Kind != "met" {
				out = append(out, it)
			}
		}
		return out
	case "collapse":
		var meetings []*ModelItem
		for _, it := range items {
			if it.Kind == "met" {
				meetings = append(meetings, it)
			}
		}
		if len(meetings) < 2 {
			return items
		}
		// The collapsed line takes the place of the first meeting.
		out := []*ModelItem{}
		for _, it := range items {
			if it.Kind != "met" {
				out = append(out, it)
			} else if it == meetings[0] {
				out = append(out, collapseMeetings(meetings))
			}
		}
		return out
	}
	return items
}

// ---- the model ----

func buildModel(days []*Day, c *Conf, r [2]string, meetings string) *Model {
	if meetings == "" {
		meetings = c.Get("meetings")
	}
	m := &Model{Client: c.Get("name"), From: r[0], To: r[1], Meetings: meetings, Days: []*ModelDay{}, ByKind: []*KindSection{}, UnknownDays: []string{}}
	title := "Work log"
	if c.Get("name") != "" {
		title = c.Get("name") + " work log"
	}
	m.Title = title + ", " + rangeLabel(r[0], r[1])
	known := 0
	for _, d := range days {
		if d.Date < r[0] || d.Date > r[1] {
			continue
		}
		md := &ModelDay{Date: d.Date, Label: dayLabel(d.Date), Hours: dayHoursOf(d), Projects: []*ModelProject{}}
		for _, p := range d.Projects {
			var items []*ModelItem
			for _, it := range p.Items {
				refs := []Ref{}
				for _, ref := range it.Refs {
					refs = append(refs, resolveRef(ref, c))
				}
				if it.Draft {
					m.Drafts++
				}
				items = append(items, &ModelItem{ID: it.ID, Text: it.Text, Kind: kindOf(it.Text, c), Hours: it.Hours, Refs: refs, Draft: it.Draft})
			}
			items = applyMeetings(items, meetings)
			if len(items) > 0 {
				md.Projects = append(md.Projects, &ModelProject{Name: p.Name, Hours: sumHours(items), Items: items})
			}
		}
		m.Days = append(m.Days, md)
		if md.Hours != nil {
			known++
			m.Total += *md.Hours
		} else {
			m.UnknownDays = append(m.UnknownDays, md.Date)
		}
	}
	m.Complete = known == len(m.Days)

	// The same items regrouped by kind, for brag docs and weekly updates.
	for _, kind := range append(append([]string{}, kindOrder...), "") {
		s := &KindSection{Kind: kind, Title: kindTitles[kind], Items: []*ModelItem{}}
		if kind == "" {
			s.Kind, s.Title = "other", "Other"
		}
		for _, d := range m.Days {
			for _, p := range d.Projects {
				for _, it := range p.Items {
					if it.Kind == kind {
						cp := *it
						cp.Date, cp.DateLabel, cp.Project = d.Date, shortDate(d.Date), p.Name
						s.Items = append(s.Items, &cp)
					}
				}
			}
		}
		if len(s.Items) > 0 {
			m.ByKind = append(m.ByKind, s)
		}
	}
	return m
}

func hOrUnknown(x *float64) string {
	if x == nil {
		return "?h"
	}
	return formatHours(*x)
}

func totalLine(m *Model) string {
	s := fmt.Sprintf("Total: %s over %s", formatHours(m.Total), plural(len(m.Days), "day"))
	if !m.Complete {
		s += fmt.Sprintf(" (incomplete: no hours yet for %s)", strings.Join(m.UnknownDays, ", "))
	}
	return s
}

func showItemHours(d *ModelDay) bool {
	return some(d.Projects, func(p *ModelProject) bool {
		return some(p.Items, func(it *ModelItem) bool { return it.Hours != nil })
	})
}

// By-kind reports are status reports, not bills, so they count work instead of totalling hours.
func countLine(m *Model) string {
	n := 0
	for _, s := range m.ByKind {
		n += len(s.Items)
	}
	return plural(n, "item") + " over " + plural(len(m.Days), "day")
}

func summary(m *Model, group string) string {
	if group == "kind" {
		return countLine(m)
	}
	return totalLine(m)
}

func draftLine(m *Model) string {
	return fmt.Sprintf("Includes %s not yet confirmed.", plural(m.Drafts, "draft item"))
}

// ---- txt ----

func toTxt(m *Model, o renderOpts) string {
	refs := func(it *ModelItem) string {
		if len(it.Refs) == 0 {
			return ""
		}
		var rs []string
		for _, r := range it.Refs {
			rs = append(rs, r.Ref)
		}
		return " (" + strings.Join(rs, ", ") + ")"
	}
	out := []string{m.Title, ""}
	finish := func(last string) string {
		out = append(out, last)
		if m.Drafts > 0 {
			out = append(out, draftLine(m))
		}
		return strings.Join(out, "\n") + "\n"
	}
	if o.group == "kind" {
		for _, s := range m.ByKind {
			out = append(out, s.Title)
			for _, it := range s.Items {
				out = append(out, fmt.Sprintf("- %s · %s · %s%s", it.DateLabel, it.Project, it.Text, refs(it)))
			}
			out = append(out, "")
		}
		return finish(countLine(m))
	}
	for _, d := range m.Days {
		if o.layout == "flat" {
			var ps []string
			for _, p := range d.Projects {
				var is []string
				for _, it := range p.Items {
					is = append(is, it.Text+refs(it))
				}
				ps = append(ps, p.Name+": "+strings.Join(is, ", "))
			}
			out = append(out, fmt.Sprintf("%s – %s – %s", d.Label, hOrUnknown(d.Hours), strings.Join(ps, "; ")))
			continue
		}
		out = append(out, fmt.Sprintf("%s – %s", d.Label, hOrUnknown(d.Hours)))
		for _, p := range d.Projects {
			out = append(out, "", p.Name)
			for _, it := range p.Items {
				out = append(out, "- "+it.Text+refs(it))
			}
		}
		out = append(out, "")
	}
	if o.layout == "flat" {
		out = append(out, "")
	}
	return finish(totalLine(m))
}

// ---- md ----

var mdSpecialRe = regexp.MustCompile("([\\\\`*_\\[\\]<>])")

func mdEscape(s string) string { return mdSpecialRe.ReplaceAllString(s, `\$1`) }

func mdRef(r Ref) string {
	if r.URL != "" {
		return fmt.Sprintf("[%s](%s)", mdEscape(r.Label), r.URL)
	}
	return "`" + r.Ref + "`"
}

func mdRefs(it *ModelItem) string {
	if len(it.Refs) == 0 {
		return ""
	}
	var rs []string
	for _, r := range it.Refs {
		rs = append(rs, mdRef(r))
	}
	return " (" + strings.Join(rs, ", ") + ")"
}

func toMd(m *Model, o renderOpts) string {
	out := []string{"# " + mdEscape(m.Title), "", "**" + summary(m, o.group) + "**"}
	if m.Drafts > 0 {
		out = append(out, "", draftLine(m))
	}
	if o.group == "kind" {
		for _, s := range m.ByKind {
			out = append(out, "", "## "+s.Title, "")
			for _, it := range s.Items {
				out = append(out, fmt.Sprintf("- **%s** · %s · %s%s", it.DateLabel, mdEscape(it.Project), mdEscape(it.Text), mdRefs(it)))
			}
		}
		return strings.Join(out, "\n") + "\n"
	}
	for _, d := range m.Days {
		out = append(out, "", fmt.Sprintf("## %s – %s", d.Label, hOrUnknown(d.Hours)))
		show := showItemHours(d)
		for _, p := range d.Projects {
			out = append(out, "", "**"+mdEscape(p.Name)+"**", "")
			for _, it := range p.Items {
				hours := ""
				if it.Hours != nil && show {
					hours = formatHours(*it.Hours) + " · "
				}
				out = append(out, "- "+hours+mdEscape(it.Text)+mdRefs(it))
			}
		}
	}
	return strings.Join(out, "\n") + "\n"
}

// ---- html ----

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;")

func esc(s string) string { return htmlEscaper.Replace(s) }

func htmlRef(r Ref) string {
	if r.URL != "" {
		return fmt.Sprintf(`<a href="%s">%s</a>`, esc(r.URL), esc(r.Label))
	}
	return fmt.Sprintf(`<span class="ref">%s</span>`, esc(r.Ref))
}

func htmlRefs(it *ModelItem) string {
	if len(it.Refs) == 0 {
		return ""
	}
	var rs []string
	for _, r := range it.Refs {
		rs = append(rs, htmlRef(r))
	}
	return ` <span class="refs">` + strings.Join(rs, " ") + `</span>`
}

// The html report's colours. theme picks light (the default), dark, or auto, which follows the
// reader's system setting. Printing always uses the light colours.
var themes = []string{"light", "dark", "auto"}

const (
	lightColors = "--bg: #fff; --fg: #1b1b1f; --muted: #6b6b76; --rule: #e6e6ea; --link: #2556c4; --chip: #f2f3f7; --warn: #b4441c;"
	darkColors  = "--bg: #151518; --fg: #ececf1; --muted: #9a9aa6; --rule: #2c2c33; --link: #8fb0ff; --chip: #23232a; --warn: #ff9a6b;"
)

func themeCSS(theme string) string {
	switch theme {
	case "dark":
		return ":root { color-scheme: dark; " + darkColors + " }"
	case "auto":
		return ":root { color-scheme: light dark; " + lightColors + " }\n  @media (prefers-color-scheme: dark) { :root { " + darkColors + " } }"
	default:
		return ":root { color-scheme: light; " + lightColors + " }"
	}
}

func toHtml(m *Model, o renderOpts) string {
	var body strings.Builder
	if o.group == "kind" {
		for _, s := range m.ByKind {
			fmt.Fprintf(&body, "\n    <section class=\"day\">\n      <h2><span>%s</span><span class=\"count\">%d</span></h2>\n      <ul>", esc(s.Title), len(s.Items))
			for _, it := range s.Items {
				fmt.Fprintf(&body, "\n        <li><span class=\"when\">%s · %s</span><br>%s%s</li>", esc(it.DateLabel), esc(it.Project), esc(it.Text), htmlRefs(it))
			}
			body.WriteString("\n      </ul>\n    </section>")
		}
	} else {
		for _, d := range m.Days {
			unknown := ""
			if d.Hours == nil {
				unknown = " unknown"
			}
			show := showItemHours(d)
			fmt.Fprintf(&body, "\n    <section class=\"day\">\n      <h2><span>%s</span><span class=\"hours%s\">%s</span></h2>\n      ", esc(d.Label), unknown, esc(hOrUnknown(d.Hours)))
			for _, p := range d.Projects {
				ph := ""
				if p.Hours != nil && len(d.Projects) > 1 && show {
					ph = fmt.Sprintf(` <span class="hours">%s</span>`, esc(hOrUnknown(p.Hours)))
				}
				fmt.Fprintf(&body, "\n      <h3>%s%s</h3>\n      <ul>", esc(p.Name), ph)
				for _, it := range p.Items {
					ih := ""
					if it.Hours != nil && show {
						ih = fmt.Sprintf(`<span class="item-hours">%s</span> `, esc(formatHours(*it.Hours)))
					}
					fmt.Fprintf(&body, "\n        <li>%s%s%s</li>", ih, esc(it.Text), htmlRefs(it))
				}
				body.WriteString("\n      </ul>")
			}
			body.WriteString("\n    </section>")
		}
	}
	var total string
	if o.group == "kind" {
		total = "<strong>" + esc(countLine(m)) + "</strong>"
	} else {
		total = fmt.Sprintf("<strong>Total %s</strong> over %s", esc(formatHours(m.Total)), plural(len(m.Days), "day"))
		if !m.Complete {
			total += fmt.Sprintf(` <span class="warn">· incomplete, no hours yet for %s</span>`, esc(strings.Join(m.UnknownDays, ", ")))
		}
	}
	drafts := ""
	if m.Drafts > 0 {
		drafts = "\n    <p class=\"total\"><span class=\"warn\">" + esc(draftLine(m)) + "</span></p>"
	}
	return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>` + esc(m.Title) + `</title>
<style>
  ` + themeCSS(o.theme) + `
  * { box-sizing: border-box; }
  body { margin: 0; background: var(--bg); color: var(--fg); font: 15px/1.55 -apple-system, BlinkMacSystemFont, "Segoe UI", Inter, sans-serif; }
  main { max-width: 760px; margin: 0 auto; padding: 40px 16px 64px; }
  header { border-bottom: 2px solid var(--fg); padding-bottom: 16px; margin-bottom: 8px; }
  h1 { font-size: 24px; line-height: 1.25; margin: 0 0 6px; }
  .total { font-size: 15px; color: var(--muted); margin: 0; }
  .total strong { color: var(--fg); font-variant-numeric: tabular-nums; }
  .total .warn { color: var(--warn); }
  .day { padding: 18px 0 6px; border-bottom: 1px solid var(--rule); break-inside: avoid; }
  h2 { display: flex; justify-content: space-between; font-size: 16px; margin: 0 0 4px; }
  h3 { font-size: 14px; color: var(--muted); margin: 12px 0 4px; font-weight: 600; }
  .hours, .count { font-variant-numeric: tabular-nums; }
  .count { color: var(--muted); font-weight: 400; }
  .hours.unknown { color: var(--warn); }
  ul { margin: 0; padding-left: 18px; }
  li { margin: 3px 0; }
  .when { font-size: 13px; color: var(--muted); }
  .item-hours { font-variant-numeric: tabular-nums; color: var(--muted); }
  .refs { white-space: nowrap; }
  .refs a, .refs .ref { font: 12px/1 ui-monospace, SFMono-Regular, Menlo, monospace; background: var(--chip); border-radius: 4px; padding: 2px 5px; margin-left: 2px; color: var(--link); text-decoration: none; }
  .refs .ref { color: var(--muted); }
  .refs a:hover { text-decoration: underline; }
  @media print {
    :root { color-scheme: light; --bg: #fff; --fg: #000; --muted: #555; --rule: #ccc; --link: #000; --chip: transparent; --warn: #b4441c; }
    main { padding: 0; max-width: none; }
    .refs a { padding: 0; }
  }
</style>
</head>
<body>
<main>
  <header>
    <h1>` + esc(m.Title) + `</h1>
    <p class="total">` + total + `</p>` + drafts + `
  </header>` + body.String() + `
</main>
</body>
</html>
`
}

// ---- csv, json ----

func csvCell(v string) string {
	if strings.ContainsAny(v, "\",\n") {
		return `"` + strings.ReplaceAll(v, `"`, `""`) + `"`
	}
	return v
}

func numCell(h *float64) string {
	if h == nil {
		return ""
	}
	return strconv.FormatFloat(*h, 'f', -1, 64)
}

func toCsv(m *Model, _ renderOpts) string {
	rows := [][]string{{"date", "day_hours", "project", "kind", "item", "item_hours", "refs", "links"}}
	for _, d := range m.Days {
		for _, p := range d.Projects {
			for _, it := range p.Items {
				var refs, links []string
				for _, r := range it.Refs {
					refs = append(refs, r.Ref)
					if r.URL != "" {
						links = append(links, r.URL)
					}
				}
				rows = append(rows, []string{d.Date, numCell(d.Hours), p.Name, it.Kind, it.Text, numCell(it.Hours), strings.Join(refs, " "), strings.Join(links, " ")})
			}
		}
	}
	var out []string
	for _, r := range rows {
		cells := make([]string, len(r))
		for i, c := range r {
			cells[i] = csvCell(c)
		}
		out = append(out, strings.Join(cells, ","))
	}
	return strings.Join(out, "\n") + "\n"
}

func toJson(m *Model, _ renderOpts) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(m); err != nil {
		panic(err)
	}
	return b.String()
}

var renderers = map[string]func(*Model, renderOpts) string{
	"txt": toTxt, "md": toMd, "html": toHtml, "csv": toCsv, "json": toJson,
}
