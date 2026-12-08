package myna

import (
	"fmt"
	"math"
	"strings"
)

// check: the rules a log has to follow (SPEC.md section 2), over the replayed log. Messages
// name an item by its day, id and the start of its text, since there are no lines to point at.

func itemPlace(it *Item) string { return fmt.Sprintf("%s %s %q", it.Day, it.ID, clip(it.Text)) }

var refNames = map[string]string{"pr": "PR", "ticket": "ticket", "url": "doc link", "scheme": "doc link"}

func refKindNames(kinds []string) string {
	var out []string
	for _, k := range kinds {
		out = append(out, refNames[k])
	}
	return strings.Join(uniq(out), " or ")
}

// checkLog returns errors (the log breaks a rule) and warnings (worth a look) for days in range.
func checkLog(l *Log, c *Conf, r [2]string) (errs, warns []string) {
	errs = append(errs, l.Errors...)
	warns = append(warns, l.Warnings...)
	shipped := map[string]*Item{} // PR → the item it shipped in, across every day so far
	for _, d := range l.Days {
		var items []*Item
		for _, p := range d.Projects {
			items = append(items, p.Items...)
		}
		inRange := d.Date >= r[0] && d.Date <= r[1]
		e := func(format string, args ...any) {
			if inRange {
				errs = append(errs, fmt.Sprintf(format, args...))
			}
		}
		w := func(format string, args ...any) {
			if inRange {
				warns = append(warns, fmt.Sprintf(format, args...))
			}
		}

		withHours := 0
		sum := 0.0
		for _, it := range items {
			if it.Hours != nil {
				withHours++
				sum += *it.Hours
			}
		}
		if withHours > 0 && withHours < len(items) {
			e("%s has hours on some items but not others; put hours on every item or on none", d.Date)
		}
		if d.Hours != nil && withHours == len(items) && len(items) > 0 && math.Abs(sum-*d.Hours) > 0.001 {
			e("%s: items add up to %s but the day says %s", d.Date, formatHours(sum), formatHours(*d.Hours))
		}
		if d.Hours != nil && *d.Hours > 0 && len(items) == 0 {
			w("%s bills %s but has no items; add what was done, or myna hours %s 0h if it doesn't bill", d.Date, formatHours(*d.Hours), d.Date)
		}
		if dayHoursOf(d) == nil {
			if isWeekend(d.Date) && d.Hours == nil {
				w("%s is a %s with no hours; ask whether it bills, then myna hours %s <h> (0h to leave it out)", d.Date, weekdayName(d.Date), d.Date)
			} else {
				w("%s has no hours yet", d.Date)
			}
		}
		for _, cl := range l.closed {
			if d.Date < cl.from || d.Date > cl.to {
				continue
			}
			for _, it := range items {
				if it.changed.After(cl.at) {
					w("%s changed after %s..%s was invoiced, so it no longer matches the invoice", itemPlace(it), cl.from, cl.to)
				}
			}
		}

		prsToday := map[string]*Item{}
		for _, it := range items {
			kind := kindOf(it.Text, c)
			if kind == "" {
				verb := firstWord(it.Text)
				if verb == "" {
					verb = clip(it.Text)
				}
				e("%s: %q isn't a known verb; reword it, or map it with myna config set kind <%s> %s", itemPlace(it), verb, strings.Join(kindOrder, "|"), verb)
			}
			var kinds []string
			for _, ref := range it.Refs {
				kinds = append(kinds, refKind(ref))
			}
			rule := refRules[kind]
			if rule.need != nil && !some(kinds, func(k string) bool { return contains(rule.need, k) }) {
				e("%s: a %s item needs a %s ref", itemPlace(it), kind, refKindNames(rule.need))
			}
			if rule.want != nil && !some(kinds, func(k string) bool { return contains(rule.want, k) }) {
				w("%s: a %s item usually links its %s", itemPlace(it), kind, refKindNames(rule.want))
			}
			for _, ref := range it.Refs {
				for _, p := range refProblems(ref, c) {
					if p.err {
						e("%s: %s", itemPlace(it), p.msg)
					} else {
						w("%s: %s", itemPlace(it), p.msg)
					}
				}
			}
			if it.Draft {
				w("%s is a draft; confirm it (myna confirm %s) or remove it", itemPlace(it), it.ID)
			}
			for _, ref := range it.Refs {
				if refKind(ref) != "pr" {
					continue
				}
				key := prKey(ref, c)
				if other := prsToday[key]; other != nil {
					e("%s: %s already has an item that day (%s); fold them into one with myna amend %s and myna remove %s", itemPlace(it), ref, other.ID, other.ID, it.ID)
				} else {
					prsToday[key] = it
				}
				if kind == "shipped" {
					if other := shipped[key]; other != nil {
						e("%s: %s already shipped on %s (%s)", itemPlace(it), ref, other.Day, other.ID)
					} else {
						shipped[key] = it
					}
				}
			}
		}
	}
	return errs, append(warns, repeatedPRs(l, c, r)...)
}

// followupTag marks an item as different work from the PR's other items in the period, such as a
// rework after review. It is the one tag myna reads.
const followupTag = "followup"

// countsForPeriod is whether an item counts toward pr-items = period's one item per PR: reviews
// don't, since each is its own round, and neither do items tagged followup.
func countsForPeriod(it *Item, c *Conf) bool {
	return kindOf(it.Text, c) != "reviewed" && !contains(it.Tags, followupTag)
}

// repeatedPRs warns, with pr-items = period, about a PR with items on more than one day of a
// billing period: usually the same work logged twice, such as "built" one day and "merged" the next.
func repeatedPRs(l *Log, c *Conf, r [2]string) []string {
	if !c.perPeriod() {
		return nil
	}
	type group struct {
		ref   string
		items []*Item
	}
	groups := map[string]*group{}
	var order []string
	for _, d := range l.daysIn(r) {
		period := safePeriod(d.Date, c)[0]
		for _, p := range d.Projects {
			for _, it := range p.Items {
				if !countsForPeriod(it, c) {
					continue
				}
				for _, ref := range it.Refs {
					key := prKey(ref, c)
					if key == "" {
						continue
					}
					g := groups[period+" "+key]
					if g == nil {
						g = &group{ref: ref}
						groups[period+" "+key] = g
						order = append(order, period+" "+key)
					}
					if n := len(g.items); n == 0 || g.items[n-1] != it {
						g.items = append(g.items, it)
					}
				}
			}
		}
	}
	var warns []string
	for _, k := range order {
		g := groups[k]
		var days, places, later []string
		for i, it := range g.items {
			days = append(days, it.Day)
			places = append(places, itemPlace(it))
			if i > 0 {
				later = append(later, it.ID)
			}
		}
		if len(uniq(days)) < 2 {
			continue
		}
		tag := "tag the later item: myna amend " + later[0] + " --tag " + followupTag
		if len(later) > 1 {
			tag = fmt.Sprintf("tag each later item with myna amend <id> --tag %s (%s)", followupTag, strings.Join(later, ", "))
		}
		warns = append(warns, fmt.Sprintf("%s has items on %d days: %s. If it's the same work, fold it into one item (myna amend, then myna remove the rest); if it's different work, %s",
			g.ref, len(uniq(days)), strings.Join(places, ", "), tag))
	}
	return warns
}

// safePeriod is the billing period a date is in, or the whole log when the client's period settings
// are broken (they are reported elsewhere), so the one-item-per-period rule never makes a command fail.
func safePeriod(date string, c *Conf) (p [2]string) {
	defer func() {
		if rec := recover(); rec != nil {
			if _, ok := rec.(userError); !ok {
				panic(rec)
			}
			p = [2]string{"0000-01-01", "9999-12-31"}
		}
	}()
	return periodContaining(date, c)
}

// itemThisPeriod is, with pr-items = period, an item on another day of date's billing period that
// names one of the PRs: the item that new work on the PR goes into. It returns the ref it matched.
func itemThisPeriod(l *Log, c *Conf, date string, prs []string) (*Item, string) {
	if !c.perPeriod() || len(prs) == 0 {
		return nil, ""
	}
	p := safePeriod(date, c)
	var best *Item
	ref := ""
	for _, it := range l.Items {
		if it.Day == date || it.Day < p[0] || it.Day > p[1] || !countsForPeriod(it, c) || (best != nil && it.Day >= best.Day) {
			continue
		}
		for _, r := range it.Refs {
			if k := prKey(r, c); k != "" && contains(prs, k) {
				best, ref = it, r // the earliest, since that's where the PR's one item lives
				break
			}
		}
	}
	return best, ref
}
