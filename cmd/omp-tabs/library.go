package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// The sidebar's third view lists the prompt templates and roles the
// extension finds for the project, grouped by the folder each file sits in:
// prompts/<category>/<name>.md and roles/<category>/<name>.md under the OMP
// agent folder or the project's .omp folder. Choosing a prompt puts /name in
// the composer. Choosing a role opens a new tab whose conversation carries
// the role. The extension may use a role's first nonempty line as its
// description when one isn't supplied.
type libraryItem struct {
	Kind        string `json:"kind"`  // "prompt" or "role"
	Name        string `json:"name"`  // a template command or a role's display name
	Title       string `json:"title"` // the name without its folders
	Key         string `json:"key"`   // a role's path under its roles folder, without .md
	Category    string `json:"category"`
	Location    string `json:"location"` // "user" or "project"
	Description string `json:"description"`
	Model       string `json:"model"`
}

const (
	viewAll = iota
	viewOpen
	viewLibrary
)

var (
	libraryName  = regexp.MustCompile(`^[^\s/\\\x00-\x1f\x7f][^\s\x00-\x1f\x7f]{0,99}$`)
	libraryModel = regexp.MustCompile(`^[^\s\-\x00-\x1f\x7f][^\s\x00-\x1f\x7f]{0,199}$`)
)

// validLibrary keeps the entries the launcher can act on.
func validLibrary(items []libraryItem) []libraryItem {
	out := items[:0]
	for _, it := range items {
		ok := it.Location == "user" || it.Location == "project"
		switch it.Kind {
		case "prompt":
			ok = ok && libraryName.MatchString(it.Name)
		case "role":
			ok = ok && validRoleName(it.Name) && it.Key != "" && utf8.RuneCountInString(it.Key) <= 200 && !strings.ContainsAny(it.Key, "\t\r\n\x00") &&
				(it.Model == "" || libraryModel.MatchString(it.Model))
		default:
			ok = false
		}
		if ok && len(out) < 500 {
			out = append(out, it)
		}
	}
	return out
}

func validRoleName(name string) bool {
	return name != "" && utf8.RuneCountInString(name) <= 60 && clean(name) == name
}

func (a *app) requestLibrary() {
	s := &a.side
	if a.active == nil || a.active.channel == "" {
		return
	}
	s.libLoading, s.libFailed = true, false
	s.libDeadline = time.Now().Add(12 * time.Second)
	if os.WriteFile(a.active.channel+".catalog", []byte("list"), 0600) != nil {
		s.libLoading, s.libFailed = false, true
	}
	a.barDirty = true
}

func (a *app) readLibrary(b []byte) {
	s := &a.side
	var items []libraryItem
	s.libLoading = false
	if s.libFailed = json.Unmarshal(b, &items) != nil || items == nil; s.libFailed {
		a.barDirty = true
		return
	}
	items = validLibrary(items)
	slices.SortStableFunc(items, func(p, q libraryItem) int {
		// Uncategorized entries come last; roles lead each category.
		return cmp.Or(
			cmp.Compare(rank(p.Category == ""), rank(q.Category == "")),
			strings.Compare(strings.ToLower(p.Category), strings.ToLower(q.Category)),
			cmp.Compare(rank(p.Kind != "role"), rank(q.Kind != "role")),
			strings.Compare(strings.ToLower(cmp.Or(p.Title, p.Name)), strings.ToLower(cmp.Or(q.Title, q.Name))),
		)
	})
	s.library = items
	a.barDirty = true
}

func rank(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (a *app) libraryRows() []panelItem {
	s := &a.side
	if len(s.library) == 0 {
		note := func(text string) panelItem { return panelItem{name: text, section: true, note: true} }
		switch {
		case s.libFailed:
			return []panelItem{note(local("读取失败，点底部重试", "Could not read. Retry below"))}
		case s.libLoading:
			return []panelItem{note(local("读取中…", "Reading…"))}
		}
		return []panelItem{
			note(local("还没有提示词或角色。", "No prompts or roles yet.")),
			note(local("按文件夹分类：", "Folders are categories:")),
			note("prompts/<" + local("分类", "category") + ">/<" + local("名字", "name") + ">.md"),
			note("roles/<" + local("分类", "category") + ">/<" + local("名字", "name") + ">.md"),
			note(local("放在 ~/.omp/agent 或项目的 .omp 下", "in ~/.omp/agent or the project's .omp")),
		}
	}
	var rows []panelItem
	category := "\x00"
	for i := range s.library {
		it := &s.library[i]
		if it.Category != category {
			category = it.Category
			title := strings.ReplaceAll(category, "/", " › ")
			if title == "" {
				title = local("未分类", "Uncategorized")
			}
			rows = append(rows, panelItem{name: clean(title), section: true})
		}
		icon, color := "/", muted
		if it.Kind == "role" {
			icon, color = "◆", accent
		}
		name := clean(cmp.Or(it.Title, it.Name))
		if it.Location == "project" {
			name += local(" · 项目", " · project")
		}
		if d := clean(it.Description); d != "" {
			name += "  " + muted + d
		}
		rows = append(rows, panelItem{name: name, icon: icon, color: color, item: it})
	}
	return rows
}

// useLibrary inserts a prompt into the active tab or opens a tab with a role.
func (a *app) useLibrary(it *libraryItem) error {
	if it.Kind == "role" {
		return a.openRole(it)
	}
	if a.active == nil || a.active.channel == "" {
		return errors.New(local("没有可插入的标签", "No tab to insert into"))
	}
	if os.WriteFile(a.active.channel+".insert", []byte(it.Name), 0600) != nil {
		return errors.New(local("无法插入提示词", "Could not insert the prompt"))
	}
	return nil
}

func (a *app) openRole(it *libraryItem) error {
	victim, confirmed, pending, err := a.guardTabLimit(func() error { return a.openRole(it) })
	if err != nil || pending {
		return err
	}
	t := &tab{id: newID(), role: it.Name, label: label{number: a.ordinaryTabCount() + 1}}
	t.launchRole = it.Location + "\t" + it.Key
	t.launchModel = it.Model
	if err := a.startTab(t); err != nil {
		return err
	}
	if a.placeNewTab(t, victim, confirmed) < 0 {
		a.discardStartedTab(t)
		return errors.New(local("无法替换标签，请重试", "Could not replace the tab. Try again."))
	}
	return nil
}

// launchExtras are the arguments and environment that give a new tab its
// launch-time model, thinking effort and role. All are consumed on the first
// start, so a restored tab or a conversation opened from history needs none
// again. A launch model applies to ordinary no-role tabs too; neither an empty
// role nor an omitted effort suppresses the explicit --model/--thinking args.
func (t *tab) launchExtras() (args, env []string) {
	if t.launchModel != "" {
		args = append(args, "--model", t.launchModel)
	}
	if t.launchEffort != "" {
		args = append(args, "--thinking", t.launchEffort)
	}
	if t.launchRole != "" {
		env = []string{"OMP_TABS_ROLE=" + t.id + "\t" + t.launchRole}
	}
	return args, env
}
