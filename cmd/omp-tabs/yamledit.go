package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// setYAML changes section.name in a settings file, or removes it when value
// is empty. People write this file by hand, so it touches one line and keeps
// the comments, order and spacing of the others. A file laid out in a way
// that has no such line is written anew by the YAML library, which keeps the
// comments. Either result must read back as the old settings with exactly
// this one changed.
func setYAML(data []byte, section, name, value string) ([]byte, error) {
	want, err := yamlValues(data)
	if err != nil {
		return nil, err
	}
	key := func(m map[string]any, name string) string {
		for k := range m {
			if strings.EqualFold(k, name) {
				return k
			}
		}
		return name
	}
	section = key(want, section)
	group, isMap := want[section].(map[string]any)
	if !isMap {
		if want[section] != nil {
			return nil, fmt.Errorf(local("%s 应当是一组设置", "%s must be a group of settings"), section)
		}
		if value == "" {
			return data, nil
		}
		group = map[string]any{}
	}
	name = key(group, name)
	if value == "" {
		delete(group, name)
	} else {
		var v any
		if err := yaml.Unmarshal([]byte(value), &v); err != nil {
			return nil, err
		}
		group[name] = v
	}
	want[section] = group
	for _, edit := range []func([]byte, string, string, string) []byte{editLine, editTree} {
		out := edit(data, section, name, value)
		if out == nil {
			continue
		}
		got, err := yamlValues(out)
		if err != nil {
			continue
		}
		if got[section] == nil {
			got[section] = map[string]any{}
		}
		if reflect.DeepEqual(got, want) {
			return out, nil
		}
	}
	return nil, errors.New(local("无法自动修改这个文件，请手动编辑", "cannot edit this file, change it by hand"))
}

func yamlValues(data []byte) (map[string]any, error) {
	values := map[string]any{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&values); err != nil && err != io.EOF {
		return nil, err
	}
	if values == nil {
		values = map[string]any{}
	}
	if err := dec.Decode(&yaml.Node{}); err != io.EOF {
		return nil, errors.New(local("设置文件只能有一个 YAML 文档", "settings must contain a single YAML document"))
	}
	return values, nil
}

// child finds a key of a mapping and its value.
func child(m *yaml.Node, name string) (key, value *yaml.Node) {
	if m != nil && m.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == name {
				return m.Content[i], m.Content[i+1]
			}
		}
	}
	return nil, nil
}

func lastLine(n *yaml.Node) int {
	last := n.Line
	for _, c := range n.Content {
		last = max(last, lastLine(c))
	}
	return last
}

func editLine(data []byte, section, name, value string) []byte {
	var doc yaml.Node
	_ = yaml.Unmarshal(data, &doc)
	var root *yaml.Node
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	text := string(data)
	end := "\n"
	if strings.Contains(text, "\r\n") {
		end = "\r\n"
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	entry := func(indent string) string { return indent + name + ": " + value + end }
	join := func() []byte { return []byte(strings.Join(lines, "")) }

	heading, group := child(root, section)
	if heading == nil {
		if value == "" {
			return data
		}
		if n := len(lines); n > 0 {
			if !strings.HasSuffix(lines[n-1], "\n") {
				lines[n-1] += end
			}
			if strings.TrimSpace(lines[n-1]) != "" {
				lines = append(lines, end)
			}
		}
		lines = append(lines, section+":"+end, entry("  "))
		return join()
	}
	key, old := child(group, name)
	if group.Style&yaml.FlowStyle != 0 || root.Style&yaml.FlowStyle != 0 {
		return nil
	}
	if key == nil {
		if value == "" {
			return data
		}
		at, indent := heading.Line, "  "
		if len(group.Content) > 0 {
			at, indent = group.Content[0].Line-1, strings.Repeat(" ", max(0, group.Content[0].Column-1))
		}
		if !strings.HasSuffix(lines[at-1], "\n") {
			lines[at-1] += end
		}
		lines = slices.Insert(lines, at, entry(indent))
		return join()
	}
	if value == "" {
		lines = slices.Delete(lines, key.Line-1, max(key.Line, lastLine(old)))
		return join()
	}
	line := lines[key.Line-1]
	colon := strings.Index(line, name)
	if colon < 0 || !strings.HasPrefix(line[colon+len(name):], ":") {
		return nil
	}
	head, rest := line[:colon+len(name)+1], line[colon+len(name)+1:]
	comment := ""
	if at := commentStart(rest); at >= 0 {
		comment = "  " + strings.TrimSpace(rest[at:])
	}
	lines[key.Line-1] = head + " " + value + comment + end
	if last := lastLine(old); last > key.Line {
		lines = slices.Delete(lines, key.Line, last)
	}
	return join()
}

func commentStart(s string) int {
	var quote rune
	for i, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '#' && i > 0 && (s[i-1] == ' ' || s[i-1] == '\t'):
			return i
		}
	}
	return -1
}

func editTree(data []byte, section, name, value string) []byte {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	put := func(m *yaml.Node, name string) *yaml.Node {
		if _, v := child(m, name); v != nil {
			return v
		}
		v := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name}, v)
		return v
	}
	group := put(doc.Content[0], section)
	if group.Kind != yaml.MappingNode {
		*group = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	}
	if value == "" {
		key, _ := child(group, name)
		if i := slices.Index(group.Content, key); i >= 0 {
			group.Content = slices.Delete(group.Content, i, i+2)
		}
	} else {
		var fresh yaml.Node
		if yaml.Unmarshal([]byte(value), &fresh) != nil || len(fresh.Content) == 0 {
			return nil
		}
		v := put(group, name)
		fresh.Content[0].LineComment = v.LineComment
		*v = *fresh.Content[0]
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if enc.Encode(&doc) != nil || enc.Close() != nil {
		return nil
	}
	return out.Bytes()
}

// saveSetting changes one setting in the file on disk, which another window
// or an editor may have changed since it was read.
func saveSetting(path, section, name, value string) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	out, err := setYAML(data, section, name, value)
	if err != nil {
		return err
	}
	if _, issues := parseSettings(out); len(issues) != 0 {
		return issues[0]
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
	f, err := os.CreateTemp(filepath.Dir(path), ".omp-tabs-*.yml")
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

// fileStamp tells whether a file changed since it was last looked at.
func fileStamp(path string) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprint(info.Size(), " ", info.ModTime().UnixNano())
}
