package myna

import (
	"fmt"
	"regexp"
	"strings"
)

// client.conf: settings, link rules and matching rules for one client (SPEC.md section 3).

var confKeys = []string{
	"name", "period", "week-start", "period-anchor", "default", "layout", "group", "meetings", "theme", "pr-items",
	"tracker", "linear-workspace", "jira-site", "ticket-keys", "github-org", "link-hosts",
	"routine", "sources", "match", "invoiced",
}

var confDefaults = map[string]string{
	"period": "semi-monthly", "week-start": "mon", "layout": "grouped", "group": "project",
	"meetings": "list", "theme": "light", "tracker": "none", "pr-items": "day",
}

// namedKeys take a name before the `=`: `repo web = ...`, `kind met = ...` and so on.
var namedKeys = []string{"repo", "kind", "fallback", "link"}

type named struct{ Name, Value string }

type Conf struct {
	vals      map[string]string
	Repos     []named // in file order, since the first alias for a repo wins
	Kinds     map[string][]string
	Fallbacks map[string]string
	Links     map[string]string
}

func (c *Conf) Get(key string) string {
	if v := c.vals[key]; v != "" {
		return v
	}
	return confDefaults[key]
}

// perPeriod is pr-items = period: a PR gets one item per billing period, not one each day.
func (c *Conf) perPeriod() bool { return c.Get("pr-items") == "period" }

func (c *Conf) repo(alias string) (string, bool) {
	for _, r := range c.Repos {
		if r.Name == alias {
			return r.Value, true
		}
	}
	return "", false
}

var (
	confLineRe    = regexp.MustCompile(`^([a-z][a-z0-9-]*)(?:\s+([A-Za-z0-9_.-]+))?\s*=\s*(.*)$`)
	confCommentRe = regexp.MustCompile(`(^|\s+)#.*$`)
	linkTmplRe    = regexp.MustCompile(`^https?://\S*\{\}\S*$`)
)

func parseConf(text, path string) (*Conf, []string) {
	c := &Conf{vals: map[string]string{}, Kinds: map[string][]string{}, Fallbacks: map[string]string{}, Links: map[string]string{}}
	for k, v := range defaultFallbacks {
		c.Fallbacks[k] = v
	}
	var problems []string
	for i, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(confCommentRe.ReplaceAllString(raw, ""))
		if line == "" {
			continue
		}
		at := fmt.Sprintf("%s:%d", path, i+1)
		m := confLineRe.FindStringSubmatch(line)
		if m == nil {
			problems = append(problems, fmt.Sprintf("%s: can't parse %q", at, strings.TrimSpace(raw)))
			continue
		}
		key, arg, value := m[1], m[2], strings.TrimSpace(m[3])
		if contains(namedKeys, key) {
			if arg == "" {
				problems = append(problems, fmt.Sprintf("%s: %q needs a name, e.g. %s <name> = ...", at, key, key))
				continue
			}
			switch key {
			case "repo":
				c.Repos = append(c.Repos, named{arg, value})
			case "link":
				if !linkTmplRe.MatchString(value) {
					problems = append(problems, fmt.Sprintf("%s: link %s needs a URL with {} where the ref goes", at, arg))
					continue
				}
				c.Links[arg] = value
			case "kind", "fallback":
				if !isKind(arg) {
					problems = append(problems, fmt.Sprintf("%s: %q isn't a kind (%s)", at, arg, strings.Join(kindOrder, ", ")))
					continue
				}
				if key == "kind" {
					c.Kinds[arg] = list(value)
				} else {
					c.Fallbacks[arg] = value
				}
			}
			continue
		}
		if arg != "" || !contains(confKeys, key) {
			name := key
			if arg != "" {
				name += " " + arg
			}
			problems = append(problems, fmt.Sprintf("%s: unknown setting %q", at, name))
			continue
		}
		if value != "" {
			c.vals[key] = value
		}
	}
	if g := c.Get("group"); g != "project" && g != "kind" {
		problems = append(problems, path+": group must be project or kind")
	}
	if m := c.Get("meetings"); m != "list" && m != "collapse" && m != "omit" {
		problems = append(problems, path+": meetings must be list, collapse or omit")
	}
	if t := c.Get("theme"); !contains(themes, t) {
		problems = append(problems, path+": theme must be light, dark or auto")
	}
	if p := c.Get("pr-items"); p != "day" && p != "period" {
		problems = append(problems, path+": pr-items must be day or period")
	}
	if d := c.Get("default"); d != "" {
		if _, ok := parseHours(d); !ok {
			problems = append(problems, fmt.Sprintf("%s: default must be hours like 8h, not %q", path, d))
		}
	}
	return c, problems
}
