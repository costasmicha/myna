package myna

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// suggest: work found in GitHub and git that the log doesn't cover yet, as proposed commands,
// or with --write as draft items (cli.go). Other sources live as recipes in sources/*.md.

type Suggestion struct {
	Source  string   `json:"source"`
	Action  string   `json:"action"` // add | amend | note
	Date    string   `json:"date,omitempty"`
	Kind    string   `json:"kind,omitempty"`
	Target  string   `json:"target,omitempty"` // amend: a PR ref or an item id
	Ref     string   `json:"ref,omitempty"`
	Refs    []string `json:"refs,omitempty"`
	AddRefs []string `json:"addRefs,omitempty"`
	Tickets []string `json:"tickets,omitempty"`
	Text    string   `json:"text,omitempty"`
	Project string   `json:"project,omitempty"`
	Note    string   `json:"note"`
	Unsure  bool     `json:"unsure,omitempty"`
}

type suggestResult struct {
	Suggestions []Suggestion `json:"suggestions"`
	Repos       []string     `json:"repos"`
	Client      string       `json:"client"`
	// Dismissed counts suggestions left out because a draft of them was removed before.
	Dismissed int `json:"dismissed"`
}

// ---- GitHub ----

type ghRepo struct {
	Name          string `json:"name"`
	NameWithOwner string `json:"nameWithOwner"`
}

type ghPR struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	Repository ghRepo `json:"repository"`
	ClosedAt   string `json:"closedAt"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
	URL        string `json:"url"`
	Author     *struct {
		Login string `json:"login"`
	} `json:"author"`
	day string // merged: the day it merged; reviews: a day it was reviewed
}

type ghWork struct {
	merged, open, reviews []ghPR
	err                   string
}

// ghSleep waits between GitHub retries; tests replace it.
var ghSleep = time.Sleep

var statusRe = regexp.MustCompile(`\b(5\d\d)\b`)

type ghError struct{ msg string }

func (g ghError) Error() string { return g.msg }

func errText(err error) string {
	var ee *exec.ExitError
	if errors.As(err, &ee) && len(ee.Stderr) > 0 {
		return string(ee.Stderr)
	}
	return err.Error()
}

// ghSearch is a GitHub PR search, retried twice on server errors (it returns 502s and 504s under load).
func (e *Env) ghSearch(args ...string) ([]ghPR, error) {
	full := append(append([]string{"search", "prs"}, args...), "--limit", "300", "--json", "number,title,repository,closedAt,createdAt,updatedAt,url,author")
	for attempt := 1; ; attempt++ {
		out, err := e.Exec(e.Cwd, "gh", full...)
		if err == nil {
			var prs []ghPR
			if jerr := json.Unmarshal([]byte(out), &prs); jerr == nil {
				return prs, nil
			} else {
				err = jerr
			}
		}
		msg := errText(err)
		if statusRe.MatchString(msg) && attempt < 3 {
			ghSleep(time.Duration(2000*attempt) * time.Millisecond)
			continue
		}
		first := strings.SplitN(msg, "\n", 2)[0]
		if i := strings.Index(first, " body:"); i != -1 {
			first = first[:i]
		}
		if len(first) > 160 {
			first = first[:160]
		}
		return nil, ghError{fmt.Sprintf("GitHub search failed (%s), so GitHub was skipped; try again in a minute", strings.TrimSpace(first))}
	}
}

// localDay is the local date of a GitHub timestamp, which GitHub gives in UTC.
func localDay(iso string) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return ""
	}
	return t.In(time.Local).Format("2006-01-02")
}

// githubWork is GitHub's side of suggest. A missing gh or a GitHub outage becomes a note, never a crash.
func (e *Env) githubWork(r [2]string, c *Conf) ghWork {
	out, err := e.Exec(e.Cwd, "gh", "api", "user", "-q", ".login")
	login := strings.TrimSpace(out)
	if err != nil || login == "" {
		return ghWork{err: "gh is not installed or not signed in (gh auth login), so GitHub was skipped"}
	}
	var owners []string
	for _, o := range list(c.Get("github-org")) {
		owners = append(owners, "--owner="+o)
	}
	updated := "--updated=>=" + r[0]
	search := func(args ...string) []ghPR {
		prs, err := e.ghSearch(append(append(args[:1:1], owners...), append(args[1:], updated)...)...)
		if err != nil {
			panic(err)
		}
		return prs
	}
	var w ghWork
	func() {
		defer func() {
			if rec := recover(); rec != nil {
				if g, ok := rec.(ghError); ok {
					w = ghWork{err: g.msg}
					return
				}
				panic(rec)
			}
		}()
		for _, pr := range search("--author=@me", "--merged") {
			if pr.day = localDay(pr.ClosedAt); pr.day >= r[0] && pr.day <= r[1] {
				w.merged = append(w.merged, pr)
			}
		}
		w.open = search("--author=@me", "--state=open")
		for _, pr := range search("--reviewed-by=@me") {
			if pr.Author != nil && pr.Author.Login == login {
				continue
			}
			out, _ := e.Exec(e.Cwd, "gh", "api", "--paginate", fmt.Sprintf("repos/%s/pulls/%d/reviews", pr.Repository.NameWithOwner, pr.Number),
				"-q", fmt.Sprintf(`.[] | select(.user.login == "%s") | .submitted_at`, login))
			var days []string
			for _, line := range strings.Split(out, "\n") {
				if d := localDay(strings.TrimSpace(line)); d != "" && d >= r[0] && d <= r[1] {
					days = append(days, d)
				}
			}
			for _, d := range uniq(days) {
				p := pr
				p.day = d
				w.reviews = append(w.reviews, p)
			}
		}
	}()
	return w
}

// ---- git ----

// findRepos is the git repos in each root folder and up to two levels below it, one per
// repository (worktrees of the same repo share history, so they collapse into one).
func (e *Env) findRepos(roots []string) []string {
	seen := map[string]bool{}
	var found []string
	var visit func(dir string, depth int)
	visit = func(dir string, depth int) {
		if fileExists(filepath.Join(dir, ".git")) {
			if common := e.git(dir, "rev-parse", "--path-format=absolute", "--git-common-dir"); common != "" {
				if key := realPath(common); !seen[key] {
					seen[key] = true
					found = append(found, dir)
				}
			}
		}
		if depth == 0 {
			return
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return
		}
		for _, d := range entries {
			if strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules" || !d.IsDir() {
				continue
			}
			visit(filepath.Join(dir, d.Name()), depth-1)
		}
	}
	for _, r := range roots {
		visit(r, 2)
	}
	return found
}

// ---- drafting ----

func ticketPattern(c *Conf) *regexp.Regexp {
	keys := list(c.Get("ticket-keys"))
	alt := "[A-Z][A-Z0-9]*"
	if len(keys) > 0 {
		for i, k := range keys {
			keys[i] = regexp.QuoteMeta(k)
		}
		alt = strings.Join(keys, "|")
	}
	return mustRe(`\b(?:` + alt + `)-\d+\b`)
}

var (
	ccPrefixRe = regexp.MustCompile(`^\w+(\([^)]*\))?!?:\s*`)
	edgeRe     = regexp.MustCompile(`^[\s:,(),-]+|[\s:,(),-]+$`)
	emptyParRe = regexp.MustCompile(`\(\s*\)`)
	spacesRe   = regexp.MustCompile(`\s+`)
)

var (
	anyTicketRe = regexp.MustCompile(`\b[A-Z][A-Z0-9]*-\d+\b`)
	loneParRe   = regexp.MustCompile(`\(\s*[,\s]*\)?\s*$|^\s*\(?[,\s]*\)`)
)

// draftText turns "fix(ABC-123): Include shipping in totals" into "<verb> include shipping in totals".
func draftText(verb, title string, c *Conf) string {
	body := ccPrefixRe.ReplaceAllString(title, "")
	body = ticketPattern(c).ReplaceAllString(body, "")
	// Any team's ticket keys are noise in the text, even ones that don't become refs.
	body = anyTicketRe.ReplaceAllString(body, "")
	body = loneParRe.ReplaceAllString(body, "")
	body = edgeRe.ReplaceAllString(body, "")
	body = emptyParRe.ReplaceAllString(body, "")
	body = spacesRe.ReplaceAllString(body, " ")
	if body != "" {
		body = strings.ToLower(body[:1]) + body[1:]
	}
	return verb + " " + body
}

type indexed struct {
	*Item
	kind    string
	prs     []string
	tickets []string
}

func indexItems(l *Log, c *Conf) []indexed {
	var out []indexed
	for _, it := range l.Items {
		x := indexed{Item: it, kind: kindOf(it.Text, c)}
		for _, r := range it.Refs {
			if k := prKey(r, c); k != "" {
				x.prs = append(x.prs, k)
			}
			if refKind(r) == "ticket" {
				x.tickets = append(x.tickets, r)
			}
		}
		out = append(out, x)
	}
	return out
}

// knownProject is the project an earlier item used for the same PR or ticket, so drafts don't need a tracker lookup.
func knownProject(items []indexed, key string, tickets []string) string {
	for i := len(items) - 1; i >= 0; i-- {
		it := items[i]
		if (key != "" && contains(it.prs, key)) || some(it.tickets, func(t string) bool { return contains(tickets, t) }) {
			return it.Project
		}
	}
	return ""
}

func firstToken(text string) string { return strings.SplitN(text, " ", 2)[0] }

func (e *Env) suggest(l *Log, client *Client, r [2]string, roots []string, cwdTop string) suggestResult {
	c := client.Conf
	items := indexItems(l, c)
	from, to := r[0], r[1]
	var out []Suggestion
	push := func(s Suggestion) { out = append(out, s) }
	tre := ticketPattern(c)

	type draft struct {
		ref, key, text, kind, project string
		tickets, refs                 []string
	}
	prDraft := func(pr ghPR, verb, kind string) draft {
		owner, _, _ := strings.Cut(pr.Repository.NameWithOwner, "/")
		ref := fmt.Sprintf("%s#%d", tokenFor(owner, pr.Repository.Name, c), pr.Number)
		tickets := uniq(tre.FindAllString(pr.Title, -1))
		key := prKey(ref, c)
		d := draft{ref: ref, key: key, tickets: tickets, refs: append(append([]string{}, tickets...), ref), text: draftText(verb, pr.Title, c), kind: kind}
		if kind == "reviewed" {
			d.project = c.Fallbacks["reviewed"]
		} else {
			d.project = knownProject(items, key, tickets)
		}
		return d
	}
	// A removed draft for the same PR (that day, or any day for an open PR) means "not this one".
	dismissed := 0
	wasDismissed := func(d draft, date string, anyDay bool) bool {
		for _, it := range l.Dismissed {
			if (anyDay || it.Day == date) && some(it.Refs, func(r string) bool { return prKey(r, c) == d.key }) {
				return true
			}
		}
		return false
	}
	add := func(d draft, date, note string, unsure bool) {
		if wasDismissed(d, date, d.kind == "built") {
			dismissed++
			return
		}
		push(Suggestion{Source: "github", Action: "add", Date: date, Kind: d.kind, Ref: d.ref, Refs: d.refs, Tickets: d.tickets, Text: d.text, Project: d.project, Note: note, Unsure: unsure})
	}

	gh := e.githubWork(r, c)
	if gh.err != "" {
		push(Suggestion{Source: "github", Action: "note", Note: gh.err})
	} else {
		for _, pr := range gh.merged {
			d := prDraft(pr, "merged", "shipped")
			// With pr-items = period, a PR has one item per billing period: when it was logged
			// earlier in the period, the merge rewords that item instead of adding one.
			periodFrom := safePeriod(pr.day, c)[0]
			var sameDay []indexed
			var shippedElsewhere, builtBefore *indexed
			shippedBefore := false
			for i, it := range items {
				if !contains(it.prs, d.key) {
					continue
				}
				if it.Day == pr.day {
					sameDay = append(sameDay, it)
					continue
				}
				if c.perPeriod() && it.Day < pr.day && it.Day >= periodFrom {
					switch it.kind {
					case "shipped":
						shippedBefore = true
					case "built":
						if builtBefore == nil || it.Day >= builtBefore.Day {
							builtBefore = &items[i]
						}
					}
				}
				if shippedElsewhere == nil && it.kind == "shipped" {
					shippedElsewhere = &items[i]
				}
			}
			if shippedBefore || some(sameDay, func(it indexed) bool { return it.kind == "shipped" }) {
				continue
			}
			// An item that day for the same ticket but without the PR is this work, missing its ref.
			var sameTicket *indexed
			if len(sameDay) == 0 {
				for i, it := range items {
					if it.Day == pr.day && len(it.prs) == 0 && some(it.tickets, func(t string) bool { return contains(d.tickets, t) }) {
						sameTicket = &items[i]
						break
					}
				}
			}
			switch {
			case len(sameDay) > 0:
				push(Suggestion{Source: "github", Action: "amend", Date: pr.day, Kind: "shipped", Target: d.ref, Ref: d.ref,
					Note: fmt.Sprintf("%s merged that day, but its item says %q", d.ref, firstToken(sameDay[0].Text)),
					Text: withMerged(sameDay[0].Text, c)})
			case sameTicket != nil:
				push(Suggestion{Source: "github", Action: "amend", Date: pr.day, Kind: "shipped", Target: sameTicket.ID, Ref: d.ref, AddRefs: []string{d.ref},
					Note: fmt.Sprintf("%s merged that day; item %s is the same ticket (%s) but says %q and lacks the PR",
						d.ref, sameTicket.ID, strings.Join(sameTicket.tickets, ", "), firstToken(sameTicket.Text)),
					Text: withMerged(sameTicket.Text, c)})
			case builtBefore != nil && l.closedOn(builtBefore.Day, c):
				push(Suggestion{Source: "github", Action: "note", Date: pr.day, Ref: d.ref,
					Note: fmt.Sprintf("%s merged; it's logged on %s (%s), which is invoiced, so the merge needs no item of its own", d.ref, builtBefore.Day, builtBefore.ID)})
			case builtBefore != nil:
				push(Suggestion{Source: "github", Action: "amend", Date: pr.day, Kind: "shipped", Target: builtBefore.ID, Ref: d.ref,
					Note: fmt.Sprintf("%s merged; it's logged on %s (%s) as %q, so say so in that item instead of adding one",
						d.ref, builtBefore.Day, builtBefore.ID, firstToken(builtBefore.Text)),
					Text: withMerged(builtBefore.Text, c)})
			case shippedElsewhere != nil:
				push(Suggestion{Source: "github", Action: "note", Date: pr.day, Ref: d.ref,
					Note: fmt.Sprintf("%s merged on %s, but the log has it as merged on %s", d.ref, pr.day, shippedElsewhere.Day)})
			default:
				add(d, pr.day, fmt.Sprintf("merged %s: %s", d.ref, pr.Title), false)
			}
		}
		for _, pr := range gh.reviews {
			d := prDraft(pr, "reviewed", "reviewed")
			if some(items, func(it indexed) bool { return it.Day == pr.day && contains(it.prs, d.key) }) {
				continue
			}
			who := "someone"
			if pr.Author != nil && pr.Author.Login != "" {
				who = pr.Author.Login
			}
			add(d, pr.day, fmt.Sprintf("reviewed %s by %s: %s", d.ref, who, pr.Title), false)
		}
		for _, pr := range gh.open {
			d := prDraft(pr, "built", "built")
			if some(items, func(it indexed) bool { return contains(it.prs, d.key) }) {
				continue
			}
			touched := ""
			for _, t := range []string{pr.UpdatedAt, pr.CreatedAt} {
				if day := localDay(t); day != "" && day >= from && day <= to {
					touched = day
					break
				}
			}
			date := touched
			if date == "" {
				date = to
			}
			add(d, date, fmt.Sprintf("open %s never appears in this range: %s", d.ref, pr.Title), touched == "")
		}
	}

	// git: days with commits and nothing logged, and ticket keys in commits that the day's items don't name.
	var rootList []string
	for _, x := range append(append([]string{}, roots...), cwdTop) {
		if x != "" {
			rootList = append(rootList, x)
		}
	}
	repos := e.findRepos(uniq(rootList))
	type repoSubjects struct {
		repo     string
		subjects []string
	}
	byDay := map[string][]*repoSubjects{}
	for _, repo := range repos {
		author := e.git(repo, "config", "user.email")
		if author == "" {
			continue
		}
		log, err := e.Exec(repo, "git", "-C", repo, "log", "--all", "--author="+author, "--since="+from+" 00:00",
			"--date=format-local:%Y-%m-%d", "--pretty=%ad%x09%s")
		if err != nil {
			continue
		}
		for _, line := range strings.Split(log, "\n") {
			day, subject, ok := strings.Cut(line, "\t")
			if !ok || day < from || day > to {
				continue
			}
			var rs *repoSubjects
			for _, x := range byDay[day] {
				if x.repo == repo {
					rs = x
				}
			}
			if rs == nil {
				rs = &repoSubjects{repo: repo}
				byDay[day] = append(byDay[day], rs)
			}
			rs.subjects = append(rs.subjects, subject)
		}
	}
	var days []string
	for d := range byDay {
		days = append(days, d)
	}
	sort.Strings(days)
	for _, day := range days {
		perRepo := byDay[day]
		var dayItems []indexed
		for _, it := range items {
			if it.Day == day {
				dayItems = append(dayItems, it)
			}
		}
		var where []string
		for _, rs := range perRepo {
			where = append(where, fmt.Sprintf("%s (%d)", filepath.Base(rs.repo), len(rs.subjects)))
		}
		weekend := ""
		if isWeekend(day) {
			weekend = ", a " + weekdayName(day)
		}
		if len(dayItems) == 0 {
			push(Suggestion{Source: "git", Action: "note", Date: day, Note: fmt.Sprintf("commits in %s%s, but nothing is logged that day", strings.Join(where, ", "), weekend)})
			continue
		}
		named := map[string]bool{}
		for _, it := range dayItems {
			for _, t := range it.tickets {
				named[t] = true
			}
			for _, t := range tre.FindAllString(it.Text, -1) {
				named[t] = true
			}
		}
		var found []string
		for _, rs := range perRepo {
			for _, s := range rs.subjects {
				found = append(found, tre.FindAllString(s, -1)...)
			}
		}
		var keys []string
		for _, k := range uniq(found) {
			if !named[k] {
				keys = append(keys, k)
			}
		}
		if len(keys) > 0 {
			push(Suggestion{Source: "git", Action: "note", Date: day, Tickets: keys, Note: fmt.Sprintf("commits mention %s, which no item that day names", strings.Join(keys, ", "))})
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	if out == nil {
		out = []Suggestion{}
	}
	if repos == nil {
		repos = []string{}
	}
	return suggestResult{Suggestions: out, Repos: repos, Client: client.Slug, Dismissed: dismissed}
}

var shellSpecialRe = regexp.MustCompile("([\"\\\\$`])")

func shellQuote(s string) string { return `"` + shellSpecialRe.ReplaceAllString(s, `\$1`) + `"` }

// commandFor is the myna command that carries out a suggestion, or "" for a note.
func commandFor(s Suggestion) string {
	switch s.Action {
	case "add":
		project := `"<the ticket's project>"`
		if s.Project != "" {
			project = shellQuote(s.Project)
		}
		return fmt.Sprintf("myna add %s %s -p %s -d %s", shellQuote(s.Text), strings.Join(s.Refs, " "), project, s.Date)
	case "amend":
		refs := ""
		if len(s.AddRefs) > 0 {
			refs = " " + strings.Join(s.AddRefs, " ")
		}
		if refKind(s.Target) == "" { // an item id names the item on any day
			return fmt.Sprintf("myna amend %s %s%s", s.Target, shellQuote(s.Text), refs)
		}
		return fmt.Sprintf("myna amend %s %s%s -d %s", s.Target, shellQuote(s.Text), refs, s.Date)
	}
	return ""
}

func (e *Env) tilde(p string) string {
	if e.Home != "" && (p == e.Home || strings.HasPrefix(p, e.Home+string(filepath.Separator))) {
		return "~" + p[len(e.Home):]
	}
	return p
}

// formatSuggestions prints what suggest found. With written drafts (suggest --write), those come
// first, and the rest are what still needs a person: amends, notes and adds without a project.
func (e *Env) formatSuggestions(res suggestResult, r [2]string, c *Conf, roots []string, written ...*Item) string {
	var out []string
	if len(written) > 0 {
		out = append(out, fmt.Sprintf("Wrote %s for %s, %s to %s. Reword each by the log skill's rules (myna amend <id> ...), then myna confirm <id> or myna remove <id>:",
			plural(len(written), "draft"), c.Get("name"), r[0], r[1]), "")
		for _, it := range written {
			out = append(out, fmt.Sprintf("  %s  %s  %s · %s", it.Day, it.ID, it.Project, itemLine(it)))
		}
		if len(res.Suggestions) > 0 {
			out = append(out, "", "Still to do by hand:")
		}
	} else {
		out = append(out, fmt.Sprintf("Suggestions for %s, %s to %s. Nothing was written; each is a draft to confirm.", c.Get("name"), r[0], r[1]))
		if len(res.Suggestions) == 0 {
			out = append(out, "", "Nothing missing: every merged PR, review, open PR and commit day is covered.")
		}
	}
	for _, s := range res.Suggestions {
		line := s.Note
		if s.Date != "" {
			line = s.Date + "  " + line
		}
		if s.Unsure {
			line += " (date is a guess)"
		}
		out = append(out, "", line)
		if cmd := commandFor(s); cmd != "" {
			out = append(out, "  "+cmd)
		}
	}
	org := ""
	if c.Get("github-org") != "" {
		org = " (" + c.Get("github-org") + ")"
	}
	var shownRoots []string
	for _, x := range roots {
		shownRoots = append(shownRoots, e.tilde(x))
	}
	under := strings.Join(shownRoots, ", ")
	if under == "" {
		under = "this folder"
	}
	n := len(res.Repos)
	repoWord := "repos"
	if n == 1 {
		repoWord = "repo"
	}
	if res.Dismissed > 0 {
		out = append(out, "", fmt.Sprintf("Left out %s whose drafts were removed before.", plural(res.Dismissed, "suggestion")))
	}
	out = append(out, "", fmt.Sprintf("Looked at GitHub%s and %d git %s under %s.", org, n, repoWord, under))
	return strings.Join(out, "\n")
}

// rootsFor is the folders to scan for git repos: the client's path match rules.
func (e *Env) rootsFor(c *Conf) []string {
	var out []string
	for _, r := range list(c.Get("match")) {
		if !strings.HasPrefix(r, "path:") {
			continue
		}
		p := strings.TrimSuffix(e.expandHome(strings.TrimSpace(r[5:])), "/")
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
