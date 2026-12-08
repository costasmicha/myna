package myna

import (
	"regexp"
	"sort"
	"strings"
)

// Kinds of work (SPEC.md, Kinds). An item's kind comes from its leading verbs, so the text stays
// natural language while rules, suggest sources and report grouping stay deterministic.

var kindOrder = []string{"shipped", "built", "reviewed", "researched", "wrote", "planned", "met", "supported"}

var builtinVerbs = map[string][]string{
	"shipped":    {"merged", "released", "deployed", "shipped", "launched"},
	"built":      {"built", "fixed", "implemented", "refactored", "designed", "prototyped", "migrated", "upgraded"},
	"reviewed":   {"reviewed", "approved", "tested"},
	"researched": {"investigated", "researched", "analysed", "analyzed", "evaluated", "explored"},
	"wrote":      {"wrote", "drafted", "documented", "specified"},
	"planned":    {"filed", "planned", "scoped", "triaged", "estimated"},
	"met":        {"met", "ran", "presented", "interviewed", "paired", "mentored", "demoed", "attended"},
	"supported":  {"supported", "handled", "responded", "resolved"},
}

var kindTitles = map[string]string{
	"shipped": "Shipped", "built": "Built", "reviewed": "Reviewed", "researched": "Researched",
	"wrote": "Wrote", "planned": "Planned", "met": "Met", "supported": "Supported",
}

// defaultFallbacks are the projects for work that has no tracker project of its own.
var defaultFallbacks = map[string]string{"reviewed": "Code review", "met": "Meetings"}

// refRules say what each kind asks of its refs: need is an error when unmet, want a warning.
var refRules = map[string]struct{ need, want []string }{
	"shipped":  {need: []string{"pr", "ticket"}},
	"built":    {need: []string{"pr", "ticket"}},
	"reviewed": {need: []string{"pr"}},
	"planned":  {need: []string{"ticket"}},
	"wrote":    {want: []string{"url", "scheme", "ticket"}},
}

func isKind(k string) bool { return contains(kindOrder, k) }
func kindIndex(k string) int {
	for i, x := range kindOrder {
		if x == k {
			return i
		}
	}
	return len(kindOrder)
}

var firstWordRe = regexp.MustCompile(`^[A-Za-z][A-Za-z'-]*`)

func firstWord(text string) string { return strings.ToLower(firstWordRe.FindString(text)) }

// verbMap is verb → kind: the built-ins, then the client's additions, which may move a verb.
func verbMap(c *Conf) map[string]string {
	m := map[string]string{}
	for _, k := range kindOrder {
		for _, v := range builtinVerbs[k] {
			m[v] = k
		}
	}
	if c != nil {
		for _, k := range kindOrder {
			for _, v := range c.Kinds[k] {
				m[strings.ToLower(v)] = k
			}
		}
	}
	return m
}

var leadingVerbRe = regexp.MustCompile(`(?i)(^|,\s*|\s+and\s+)([a-z][a-z'-]*)`)

// kindOf is an item's kind from its leading verbs. When it starts with several ("filed and merged
// ...", "built, tested and shipped ..."), the most significant kind wins, in kindOrder.
func kindOf(text string, c *Conf) string {
	m := verbMap(c)
	var kinds []string
	verbs, _ := leadingVerbs(text, m)
	for _, v := range verbs {
		kinds = append(kinds, m[strings.ToLower(v)])
	}
	if len(kinds) == 0 {
		return ""
	}
	sort.SliceStable(kinds, func(i, j int) bool { return kindIndex(kinds[i]) < kindIndex(kinds[j]) })
	return kinds[0]
}

// leadingVerbs is the run of known verbs an item starts with, as written, and where the run ends.
func leadingVerbs(text string, m map[string]string) (verbs []string, end int) {
	for _, loc := range leadingVerbRe.FindAllStringSubmatchIndex(text, -1) {
		if loc[0] != end {
			break // only a run of verbs at the very start counts
		}
		v := text[loc[4]:loc[5]]
		if _, ok := m[strings.ToLower(v)]; !ok {
			break
		}
		verbs = append(verbs, v)
		end = loc[1]
	}
	return verbs, end
}

// withMerged is an item's text once its PR has merged: "fixed the export timeout" becomes
// "fixed and merged the export timeout", so the item keeps what the work was.
func withMerged(text string, c *Conf) string {
	m := verbMap(c)
	verbs, end := leadingVerbs(text, m)
	if some(verbs, func(v string) bool { return m[strings.ToLower(v)] == "shipped" }) {
		return text
	}
	if len(verbs) == 0 {
		return "merged " + text
	}
	verbs = append(verbs, "merged")
	return strings.Join(verbs[:len(verbs)-1], ", ") + " and merged" + text[end:]
}
