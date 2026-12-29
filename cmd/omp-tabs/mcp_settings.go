package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/DingTom23/omp-tabs/internal/yamledit"
	"go.yaml.in/yaml/v3"
)

const settingsMcpGroup = 4

type mcpServerItem struct {
	Name            string
	Source          string // "user", "project", or "runtime"
	GlobalDisabled  bool
	ProjectDisabled bool
	Loaded          bool
}

type jsonMcpFile struct {
	McpServers      map[string]jsonMcpServer `json:"mcpServers"`
	DisabledServers []string                 `json:"disabledServers"`
}

type jsonMcpServer struct {
	Enabled *bool `json:"enabled"`
}

func projectConfigPath(cwd string) string {
	if cwd == "" {
		return ""
	}
	return filepath.Join(cwd, ".omp", "config.yml")
}

func readJSONMcpFile(path string) (jsonMcpFile, bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return jsonMcpFile{}, false
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	var parsed jsonMcpFile
	if err := json.Unmarshal(data, &parsed); err != nil {
		return jsonMcpFile{}, false
	}
	return parsed, true
}

func parseDisabledExtensionsYAML(data []byte) ([]string, error) {
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, err
	}
	for k, v := range root {
		if !strings.EqualFold(k, "disabledExtensions") {
			continue
		}
		raw, ok := v.([]any)
		if !ok {
			return nil, nil
		}
		out := make([]string, 0, len(raw))
		for _, entry := range raw {
			if s, ok := entry.(string); ok {
				out = append(out, s)
			}
		}
		return out, nil
	}
	return nil, nil
}

func readDisabledExtensionsFile(path string) ([]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return parseDisabledExtensionsYAML(data)
}

func readProjectMcpDisabled(cwd string) ([]string, error) {
	list, err := readDisabledExtensionsFile(projectConfigPath(cwd))
	if err != nil {
		return nil, err
	}
	return extractMcpDisabledNames(list), nil
}

func extractMcpDisabledNames(entries []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, entry := range entries {
		if name, ok := strings.CutPrefix(entry, "mcp:"); ok && name != "" && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func discoverProjectMcp(cwd, agentDir string, loaded []string) ([]mcpServerItem, []string, error) {
	type entry struct {
		name            string
		hasUser         bool
		userDisabled    bool
		hasProject      bool
		projectDisabled bool
	}
	entries := map[string]*entry{}
	get := func(name string) *entry {
		e := entries[name]
		if e == nil {
			e = &entry{name: name}
			entries[name] = e
		}
		return e
	}

	userDisabledServers := map[string]bool{}
	if agentDir != "" {
		for _, name := range []string{"mcp.json", ".mcp.json"} {
			cfg, ok := readJSONMcpFile(filepath.Join(agentDir, name))
			if !ok {
				continue
			}
			for _, d := range cfg.DisabledServers {
				if d != "" {
					userDisabledServers[d] = true
				}
			}
			for srvName, srv := range cfg.McpServers {
				if srvName == "" {
					continue
				}
				e := get(srvName)
				if !e.hasUser {
					e.hasUser = true
					e.userDisabled = srv.Enabled != nil && !*srv.Enabled
				}
			}
		}
	}

	if cwd != "" {
		projectFiles := []string{
			filepath.Join(cwd, ".omp", "mcp.json"),
			filepath.Join(cwd, ".omp", ".mcp.json"),
			filepath.Join(cwd, "mcp.json"),
			filepath.Join(cwd, ".mcp.json"),
		}
		for _, path := range projectFiles {
			cfg, ok := readJSONMcpFile(path)
			if !ok {
				continue
			}
			for srvName, srv := range cfg.McpServers {
				if srvName == "" {
					continue
				}
				e := get(srvName)
				if !e.hasProject {
					e.hasProject = true
					e.projectDisabled = srv.Enabled != nil && !*srv.Enabled
				}
			}
		}
	}

	globalDisabledExt := map[string]bool{}
	if agentDir != "" {
		if list, err := readDisabledExtensionsFile(filepath.Join(agentDir, "config.yml")); err == nil {
			for _, name := range extractMcpDisabledNames(list) {
				globalDisabledExt[name] = true
			}
		}
	}

	var projErr error
	projectDisabledList, err := readProjectMcpDisabled(cwd)
	if err != nil {
		projErr = err
	}
	projectDisabledSet := map[string]bool{}
	for _, name := range projectDisabledList {
		projectDisabledSet[name] = true
		get(name)
	}

	loadedSet := map[string]bool{}
	for _, name := range loaded {
		if name != "" {
			loadedSet[name] = true
			get(name)
		}
	}

	items := make([]mcpServerItem, 0, len(entries))
	for _, e := range entries {
		source := "runtime"
		switch {
		case e.hasProject:
			source = "project"
		case e.hasUser:
			source = "user"
		}
		globalDisabled := false
		if globalDisabledExt[e.name] || userDisabledServers[e.name] {
			globalDisabled = true
		} else if e.hasProject {
			globalDisabled = e.projectDisabled
		} else if e.hasUser {
			globalDisabled = e.userDisabled
		}
		// A server defined in a project mcp.json with enabled != false can still
		// be listed globally disabled only when disabledExtensions/disabledServers holds it.
		items = append(items, mcpServerItem{
			Name:            e.name,
			Source:          source,
			GlobalDisabled:  globalDisabled,
			ProjectDisabled: projectDisabledSet[e.name],
			Loaded:          loadedSet[e.name],
		})
	}
	slices.SortFunc(items, func(a, b mcpServerItem) int {
		return cmp.Or(
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)),
			cmp.Compare(a.Name, b.Name),
		)
	})
	return items, projectDisabledList, projErr
}

func saveProjectMcpDisabled(cwd string, disabled []string) error {
	path := projectConfigPath(cwd)
	if path == "" {
		return errors.New(local("未找到项目目录", "Project directory is unavailable"))
	}
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	existing, err := parseDisabledExtensionsYAML(data)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	var merged []string
	for _, entry := range existing {
		if strings.HasPrefix(entry, "mcp:") {
			continue
		}
		if entry != "" && !seen[entry] {
			seen[entry] = true
			merged = append(merged, entry)
		}
	}
	cleanDisabled := make([]string, 0, len(disabled))
	seenMcp := map[string]bool{}
	for _, name := range disabled {
		name = strings.TrimSpace(name)
		if name == "" || seenMcp[name] {
			continue
		}
		seenMcp[name] = true
		cleanDisabled = append(cleanDisabled, name)
	}
	slices.Sort(cleanDisabled)
	for _, name := range cleanDisabled {
		key := "mcp:" + name
		if !seen[key] {
			seen[key] = true
			merged = append(merged, key)
		}
	}

	out, err := yamledit.SetTopLevelList(data, "disabledExtensions", merged, local)
	if err != nil {
		return err
	}
	if len(bytes.TrimSpace(bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")))) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if bytes.Equal(out, data) {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".config-*.yml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(out)
	if e := f.Chmod(mode); err == nil && mode != 0o600 {
		err = e
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (a *app) openSettingsGroup(group int) {
	a.closeFind()
	if group < 0 || group >= len(settingsGroups) {
		group = 0
	}
	if a.page == nil {
		if a.activePrompt() != nil || a.pasting {
			return
		}
		if a.voice.origin == a.active {
			if a.voiceActive() {
				a.voiceCancel()
			} else if a.voiceErrorShown() {
				a.voiceDismissError()
			}
		}
		if a.side.open && a.side.width == a.total {
			a.togglePanel()
		}
		a.deselect()
		a.foldDown = nil
		a.side.focus = false
		if a.active != nil {
			a.active.subs.closeView()
		}
		a.page = &settingsPage{group: group}
		a.dirty, a.barDirty = true, true
		a.settingsCheck = time.Time{}
		a.pollSettings(time.Now())
	} else {
		a.voiceCloseOverlays()
		a.page = &settingsPage{group: group}
		a.dirty = true
	}
	if group == settingsVoiceGroup {
		a.voiceRequestStatus()
	}
	if group == settingsMcpGroup {
		a.refreshProjectMcp()
	}
}

func (a *app) refreshProjectMcp() {
	if a.page == nil {
		return
	}
	var loaded []string
	if a.active != nil {
		loaded = a.active.mcpLoaded
	}
	items, _, err := discoverProjectMcp(a.cwd, ompAgentDir(), loaded)
	a.page.mcpItems = items
	if err != nil {
		a.page.mcpErr = clean(err.Error())
	} else {
		a.page.mcpErr = ""
	}
	a.dirty = true
}

func (a *app) mcpPreferences() []preference {
	p := a.page
	if p == nil {
		return nil
	}
	if p.mcpErr != "" {
		return []preference{{
			section: "mcp",
			kind:    "info",
			name:    "error",
			label:   local("无法读取 .omp/config.yml", "Cannot read .omp/config.yml"),
			value:   local("请检查 YAML", "Check YAML"),
			help:    p.mcpErr,
		}}
	}
	if len(p.mcpItems) == 0 {
		return []preference{{
			section: "mcp",
			kind:    "info",
			name:    "empty",
			label:   local("未发现 MCP 服务器", "No MCP servers found"),
			value:   "—",
			help:    local("在 ~/.omp/agent/mcp.json 或项目 .omp/mcp.json 中配置的 MCP 会显示在这里。", "Servers configured in ~/.omp/agent/mcp.json or .omp/mcp.json appear here."),
		}}
	}
	rows := make([]preference, 0, len(p.mcpItems))
	for _, item := range p.mcpItems {
		checked := !item.ProjectDisabled && !item.GlobalDisabled
		var status, sourceLabel, help string
		switch item.Source {
		case "project":
			sourceLabel = local("项目配置", "project config")
		case "user":
			sourceLabel = local("全局配置", "global config")
		default:
			sourceLabel = local("运行时", "runtime")
		}
		switch {
		case item.GlobalDisabled && !item.ProjectDisabled:
			status = local("全局已禁用", "Disabled globally")
			help = fmt.Sprintf(local("来源：%s · 已在全局配置中禁用，请先在全局配置中启用。", "Source: %s · Disabled globally; re-enable it in global config first."), sourceLabel)
		case item.ProjectDisabled:
			status = local("本项目已禁用", "Disabled here")
			help = fmt.Sprintf(local("来源：%s · 已写入 .omp/config.yml 的 disabledExtensions。按 Space/Enter 重新启用。", "Source: %s · Listed in .omp/config.yml disabledExtensions. Press Space/Enter to enable."), sourceLabel)
		case !item.Loaded:
			status = local("已启用 · 需重载", "Enabled · reload")
			help = fmt.Sprintf(local("来源：%s · 当前会话未加载此 MCP，新开标签页或运行 /reload 后连接。", "Source: %s · Not loaded in this session yet; open a new tab or run /reload."), sourceLabel)
		default:
			status = local("已启用", "Enabled")
			help = fmt.Sprintf(local("来源：%s · 取消勾选会立即隐藏当前会话中的工具，并写入 .omp/config.yml。", "Source: %s · Unchecking hides its tools immediately and saves to .omp/config.yml."), sourceLabel)
		}
		rows = append(rows, preference{
			section: "mcp",
			kind:    "check",
			name:    item.Name,
			label:   item.Name,
			value:   status,
			help:    help,
			checked: checked,
		})
	}
	return rows
}

func (a *app) broadcastProjectMcp(disabled []string, skip *tab) {
	if disabled == nil {
		disabled = []string{}
	}
	data, err := json.Marshal(struct {
		Disabled []string `json:"disabled"`
	}{Disabled: disabled})
	if err != nil {
		return
	}
	for _, t := range a.tabs {
		if t == skip || t.dormant || t.channel == "" {
			continue
		}
		path := t.channel + ".mcp"
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o600); err == nil {
			_ = os.Rename(tmp, path)
		}
	}
}

func (a *app) toggleProjectMcp(name string) {
	p := a.page
	if p == nil {
		return
	}
	idx := slices.IndexFunc(p.mcpItems, func(it mcpServerItem) bool { return it.Name == name })
	if idx < 0 {
		return
	}
	item := p.mcpItems[idx]
	if item.GlobalDisabled && !item.ProjectDisabled {
		p.message = fmt.Sprintf(local("%s 已在全局配置中禁用，请先在全局配置中启用", "%s is disabled globally; enable it in global config first"), item.Name)
		return
	}
	wantDisabled := !item.ProjectDisabled
	var disabled []string
	for _, it := range p.mcpItems {
		d := it.ProjectDisabled
		if it.Name == name {
			d = wantDisabled
		}
		if d {
			disabled = append(disabled, it.Name)
		}
	}
	if err := saveProjectMcpDisabled(a.cwd, disabled); err != nil {
		p.message = clean(err.Error())
		return
	}
	a.broadcastProjectMcp(disabled, nil)
	a.refreshProjectMcp()
	if !wantDisabled && !item.Loaded {
		p.message = fmt.Sprintf(local("已启用 %q；新开标签页或运行 /reload 后连接", "Enabled %q; open a new tab or run /reload to connect"), item.Name)
	} else {
		p.message = ""
	}
}

func (a *app) resetProjectMcp() {
	p := a.page
	if p == nil {
		return
	}
	var needReload bool
	for _, it := range p.mcpItems {
		if it.ProjectDisabled && !it.Loaded {
			needReload = true
		}
	}
	if err := saveProjectMcpDisabled(a.cwd, nil); err != nil {
		p.message = clean(err.Error())
		return
	}
	a.broadcastProjectMcp(nil, nil)
	a.refreshProjectMcp()
	if needReload {
		p.message = local("已清空本项目 MCP 黑名单；新开标签页或运行 /reload 后连接未加载项", "Cleared project MCP blacklist; open a new tab or run /reload to connect unloaded servers")
	} else {
		p.message = ""
	}
}

func (a *app) applyMcpState(t *tab, data []byte) {
	var msg struct {
		Loaded []string `json:"loaded"`
	}
	if json.Unmarshal(data, &msg) != nil {
		return
	}
	seen := map[string]bool{}
	loaded := make([]string, 0, len(msg.Loaded))
	for _, name := range msg.Loaded {
		if name != "" && !seen[name] {
			seen[name] = true
			loaded = append(loaded, name)
		}
	}
	slices.Sort(loaded)
	t.mcpLoaded = loaded
	if a.page != nil && a.page.group == settingsMcpGroup && t == a.active {
		a.refreshProjectMcp()
	}
}

func (a *app) handleMcpSync(t *tab) {
	disabled, err := readProjectMcpDisabled(a.cwd)
	if err != nil {
		if a.page != nil && a.page.group == settingsMcpGroup {
			a.page.mcpErr = clean(err.Error())
			a.dirty = true
		}
		return
	}
	a.broadcastProjectMcp(disabled, t)
	if a.page != nil && a.page.group == settingsMcpGroup {
		a.refreshProjectMcp()
	}
}
