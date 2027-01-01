// Package yamledit changes one setting in a YAML file while keeping the
// comments, order and spacing of the other lines.
package yamledit

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// Translate localizes a user-facing message: zh for a Chinese UI, en
// otherwise. A nil Translate falls back to English.
type Translate func(zh, en string) string

func (t Translate) local(zh, en string) string {
	if t == nil {
		return en
	}
	return t(zh, en)
}

// Set changes section.name in a settings file, or removes it when value
// is empty. People write this file by hand, so it touches one line and keeps
// the comments, order and spacing of the others. A file laid out in a way
// that has no such line is written anew by the YAML library, which keeps the
// comments. Either result must read back as the old settings with exactly
// this one changed.
func Set(data []byte, section, name, value string, tr Translate) ([]byte, error) {
	want, err := values(data, tr)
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
			return nil, fmt.Errorf(tr.local("%s 应当是一组设置", "%s must be a group of settings"), section)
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
		out := safeEdit(func() []byte { return edit(data, section, name, value) })
		if out == nil {
			continue
		}
		got, err := values(out, tr)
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
	return nil, errors.New(tr.local("无法自动修改这个文件，请手动编辑", "cannot edit this file, change it by hand"))
}

func values(data []byte, tr Translate) (map[string]any, error) {
	values := map[string]any{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&values); err != nil && err != io.EOF {
		return nil, err
	}
	if values == nil {
		values = map[string]any{}
	}
	if err := dec.Decode(&yaml.Node{}); err != io.EOF {
		return nil, errors.New(tr.local("设置文件只能有一个 YAML 文档", "settings must contain a single YAML document"))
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

// hasNonLFBreak reports whether text uses line breaks other than LF/CRLF
// (bare CR, NEL, LS, PS). yaml.v3 counts those as line breaks when assigning
// Node.Line, which breaks the 1:1 mapping with LF-split lines used by the
// line-based editors; those files fall back to the tree editor instead.
func hasNonLFBreak(text string) bool {
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		switch r {
		case '\r':
			if i+1 >= len(text) || text[i+1] != '\n' {
				return true
			}
		case '\u0085', '\u2028', '\u2029':
			return true
		}
		i += size
	}
	return false
}

// safeEdit runs a line-based editor and turns any out-of-range index into a
// nil result so Set/SetTopLevelList fall back to the tree editor instead of
// panicking on unexpected YAML layouts.
func safeEdit(edit func() []byte) (out []byte) {
	defer func() {
		if recover() != nil {
			out = nil
		}
	}()
	return edit()
}

func editLine(data []byte, section, name, value string) []byte {
	var doc yaml.Node
	_ = yaml.Unmarshal(data, &doc)
	var root *yaml.Node
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	text := string(data)
	if hasNonLFBreak(text) {
		return nil
	}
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
		if at < 0 || at > len(lines) {
			return nil
		}
		if at > 0 && !strings.HasSuffix(lines[at-1], "\n") {
			lines[at-1] += end
		}
		lines = slices.Insert(lines, at, entry(indent))
		return join()
	}
	if value == "" {
		start, stop := key.Line-1, max(key.Line, lastLine(old))
		if start < 0 || start >= len(lines) || stop > len(lines) {
			return nil
		}
		lines = slices.Delete(lines, start, stop)
		return join()
	}
	if key.Line-1 < 0 || key.Line-1 >= len(lines) {
		return nil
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
		if last > len(lines) {
			return nil
		}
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

// SetTopLevelList replaces or removes a top-level string sequence in a YAML
// file while preserving comments, order, line endings, and other keys. When
// items is empty the key is deleted; if the resulting document is blank it
// returns an empty slice.
func SetTopLevelList(data []byte, name string, items []string, tr Translate) ([]byte, error) {
	want, err := values(data, tr)
	if err != nil {
		return nil, err
	}
	key := name
	for k := range want {
		if strings.EqualFold(k, name) {
			key = k
			break
		}
	}
	if len(items) == 0 {
		if _, ok := want[key]; !ok {
			return data, nil
		}
		delete(want, key)
	} else {
		list := make([]any, len(items))
		for i, item := range items {
			list[i] = item
		}
		want[key] = list
	}
	for _, edit := range []func([]byte, string, []string) []byte{editTopLevelListLine, editTopLevelListTree} {
		out := safeEdit(func() []byte { return edit(data, key, items) })
		if out == nil {
			continue
		}
		got, err := values(out, tr)
		if err != nil {
			continue
		}
		if reflect.DeepEqual(got, want) {
			return out, nil
		}
	}
	return nil, errors.New(tr.local("无法自动修改这个文件，请手动编辑", "cannot edit this file, change it by hand"))
}

func formatYAMLItem(s string) string {
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(&yaml.Node{Kind: yaml.ScalarNode, Value: s}); err != nil {
		_ = enc.Close()
		return s
	}
	_ = enc.Close()
	return strings.TrimSuffix(strings.TrimSuffix(b.String(), "\n"), "\r")
}

func editTopLevelListLine(data []byte, name string, items []string) []byte {
	var doc yaml.Node
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))) > 0 {
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil
		}
	}
	var root *yaml.Node
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	if root != nil && root.Kind != yaml.MappingNode {
		return nil
	}
	if root != nil && root.Style&yaml.FlowStyle != 0 {
		return nil
	}
	text := string(data)
	if hasNonLFBreak(text) {
		return nil
	}
	end := "\n"
	if strings.Contains(text, "\r\n") {
		end = "\r\n"
	}
	var lines []string
	if text != "" {
		lines = strings.SplitAfter(text, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	formatBlock := func(comment string) []string {
		block := make([]string, 0, len(items)+1)
		block = append(block, name+":"+comment+end)
		for _, item := range items {
			block = append(block, "  - "+formatYAMLItem(item)+end)
		}
		return block
	}
	join := func(ls []string) []byte {
		out := []byte(strings.Join(ls, ""))
		trimmed := bytes.TrimSpace(bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")))
		if len(trimmed) == 0 {
			return []byte{}
		}
		return out
	}

	keyNode, valNode := child(root, name)
	if keyNode == nil {
		if len(items) == 0 {
			return data
		}
		if n := len(lines); n > 0 {
			if !strings.HasSuffix(lines[n-1], "\n") {
				lines[n-1] += end
			}
			if strings.TrimSpace(strings.TrimPrefix(lines[n-1], "\xef\xbb\xbf")) != "" {
				lines = append(lines, end)
			}
		}
		lines = append(lines, formatBlock("")...)
		return join(lines)
	}
	if len(items) == 0 {
		start := keyNode.Line - 1
		stop := max(keyNode.Line, lastLine(valNode))
		if start < 0 || start >= len(lines) || stop > len(lines) {
			return nil
		}
		lines = slices.Delete(lines, start, stop)
		// Drop a single blank separator line that was only separating the removed block.
		if start > 0 && start <= len(lines) && strings.TrimSpace(lines[start-1]) == "" {
			if start == len(lines) || strings.TrimSpace(lines[start]) == "" {
				lines = slices.Delete(lines, start-1, start)
			}
		}
		return join(lines)
	}
	start := keyNode.Line - 1
	stop := max(keyNode.Line, lastLine(valNode))
	if start < 0 || start >= len(lines) || stop > len(lines) {
		return nil
	}
	comment := ""
	line := lines[start]
	if colon := strings.Index(line, name); colon >= 0 && strings.HasPrefix(line[colon+len(name):], ":") {
		rest := line[colon+len(name)+1:]
		if at := commentStart(rest); at >= 0 {
			comment = "  " + strings.TrimSpace(rest[at:])
		}
	}
	// Keep standalone comments that lived inside the list block and reuse the
	// original lines of items that survive, so inline comments survive too.
	var inner []string
	for _, l := range lines[start+1 : stop] {
		body := strings.TrimRight(l, "\r\n")
		if strings.HasPrefix(strings.TrimSpace(body), "#") {
			inner = append(inner, body+end)
		}
	}
	indent := "  "
	keepLine := map[string]string{}
	if valNode.Kind == yaml.SequenceNode && valNode.Style&yaml.FlowStyle == 0 {
		if len(valNode.Content) > 0 {
			if at := valNode.Content[0].Line - 1; at >= start+1 && at < stop {
				raw := strings.TrimRight(lines[at], "\r\n")
				indent = raw[:len(raw)-len(strings.TrimLeft(raw, " \t"))]
			}
		}
		for _, n := range valNode.Content {
			if n.Kind != yaml.ScalarNode || n.Style&(yaml.LiteralStyle|yaml.FoldedStyle) != 0 {
				continue
			}
			at := n.Line - 1
			if at <= start || at >= stop || lastLine(n) != n.Line {
				continue
			}
			body := strings.TrimSpace(strings.TrimRight(lines[at], "\r\n"))
			if !strings.HasPrefix(body, "-") {
				continue
			}
			if _, dup := keepLine[n.Value]; !dup {
				keepLine[n.Value] = indent + strings.TrimLeft(body, " \t") + end
			}
		}
	}
	block := make([]string, 0, 1+len(inner)+len(items))
	block = append(block, name+":"+comment+end)
	block = append(block, inner...)
	for _, item := range items {
		if reuse, ok := keepLine[item]; ok {
			block = append(block, reuse)
			continue
		}
		block = append(block, indent+"- "+formatYAMLItem(item)+end)
	}
	lines = slices.Replace(lines, start, stop, block...)
	return join(lines)
}

func editTopLevelListTree(data []byte, name string, items []string) []byte {
	var doc yaml.Node
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))) == 0 {
		if len(items) == 0 {
			return []byte{}
		}
		doc = yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
	} else if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	if len(items) == 0 {
		key, _ := child(root, name)
		if i := slices.Index(root.Content, key); i >= 0 {
			root.Content = slices.Delete(root.Content, i, i+2)
		}
		if len(root.Content) == 0 && root.HeadComment == "" && root.FootComment == "" {
			return []byte{}
		}
	} else {
		seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range items {
			seq.Content = append(seq.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: item})
		}
		if _, existing := child(root, name); existing != nil {
			seq.LineComment = existing.LineComment
			*existing = *seq
		} else {
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name}, seq)
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if enc.Encode(&doc) != nil || enc.Close() != nil {
		return nil
	}
	return out.Bytes()
}

// SetTopLevelScalar updates, inserts, or removes a top-level scalar key in a
// YAML file while preserving comments, key order, and line endings. When
// value is empty the key is deleted.
func SetTopLevelScalar(data []byte, name, value string, tr Translate) ([]byte, error) {
	want, err := values(data, tr)
	if err != nil {
		return nil, err
	}
	key := name
	for k := range want {
		if strings.EqualFold(k, name) {
			key = k
			break
		}
	}
	if value == "" {
		if _, ok := want[key]; !ok {
			return data, nil
		}
		delete(want, key)
	} else {
		var v any
		if err := yaml.Unmarshal([]byte(value), &v); err != nil {
			return nil, err
		}
		want[key] = v
	}
	for _, edit := range []func([]byte, string, string) []byte{editTopLevelScalarLine, editTopLevelScalarTree} {
		out := safeEdit(func() []byte { return edit(data, key, value) })
		if out == nil {
			continue
		}
		got, err := values(out, tr)
		if err != nil {
			continue
		}
		if reflect.DeepEqual(got, want) {
			return out, nil
		}
	}
	return nil, errors.New(tr.local("无法自动修改这个文件，请手动编辑", "cannot edit this file, change it by hand"))
}

func editTopLevelScalarLine(data []byte, name, value string) []byte {
	var doc yaml.Node
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))) > 0 {
		if err := yaml.Unmarshal(data, &doc); err != nil {
			return nil
		}
	}
	var root *yaml.Node
	if len(doc.Content) > 0 {
		root = doc.Content[0]
	}
	if root != nil && (root.Kind != yaml.MappingNode || root.Style&yaml.FlowStyle != 0) {
		return nil
	}
	text := string(data)
	if hasNonLFBreak(text) {
		return nil
	}
	end := "\n"
	if strings.Contains(text, "\r\n") {
		end = "\r\n"
	}
	var lines []string
	if text != "" {
		lines = strings.SplitAfter(text, "\n")
		if len(lines) > 0 && lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
	}
	join := func(ls []string) []byte {
		out := []byte(strings.Join(ls, ""))
		if len(bytes.TrimSpace(bytes.TrimPrefix(out, []byte("\xef\xbb\xbf")))) == 0 {
			return []byte{}
		}
		return out
	}
	keyNode, valNode := child(root, name)
	if keyNode == nil {
		if value == "" {
			return data
		}
		if n := len(lines); n > 0 {
			if !strings.HasSuffix(lines[n-1], "\n") {
				lines[n-1] += end
			}
			if strings.TrimSpace(strings.TrimPrefix(lines[n-1], "\xef\xbb\xbf")) != "" {
				lines = append(lines, end)
			}
		}
		lines = append(lines, name+": "+value+end)
		return join(lines)
	}
	start := keyNode.Line - 1
	stop := max(keyNode.Line, lastLine(valNode))
	if start < 0 || start >= len(lines) || stop > len(lines) {
		return nil
	}
	if value == "" {
		lines = slices.Delete(lines, start, stop)
		return join(lines)
	}
	line := lines[start]
	colon := strings.Index(line, name)
	if colon < 0 || !strings.HasPrefix(line[colon+len(name):], ":") {
		return nil
	}
	head, rest := line[:colon+len(name)+1], line[colon+len(name)+1:]
	comment := ""
	if at := commentStart(rest); at >= 0 {
		comment = "  " + strings.TrimSpace(rest[at:])
	}
	lines[start] = head + " " + value + comment + end
	if stop > start+1 {
		lines = slices.Delete(lines, start+1, stop)
	}
	return join(lines)
}

func editTopLevelScalarTree(data []byte, name, value string) []byte {
	var doc yaml.Node
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))) == 0 {
		if value == "" {
			return []byte{}
		}
		doc = yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
	} else if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	if value == "" {
		key, _ := child(root, name)
		if i := slices.Index(root.Content, key); i >= 0 {
			root.Content = slices.Delete(root.Content, i, i+2)
		}
		if len(root.Content) == 0 && root.HeadComment == "" && root.FootComment == "" {
			return []byte{}
		}
	} else {
		var fresh yaml.Node
		if yaml.Unmarshal([]byte(value), &fresh) != nil || len(fresh.Content) == 0 {
			return nil
		}
		if _, existing := child(root, name); existing != nil {
			fresh.Content[0].LineComment = existing.LineComment
			*existing = *fresh.Content[0]
		} else {
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: name}, fresh.Content[0])
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if enc.Encode(&doc) != nil || enc.Close() != nil {
		return nil
	}
	return out.Bytes()
}

// SetPath updates, inserts, or removes a nested mapping key at path in a YAML
// file while preserving comments and unrelated keys. Empty value deletes the
// leaf key (without pruning non-empty ancestor maps).
func SetPath(data []byte, path []string, value string, tr Translate) ([]byte, error) {
	if len(path) == 0 {
		return nil, errors.New(tr.local("配置路径不能为空", "setting path cannot be empty"))
	}
	if len(path) == 1 {
		return SetTopLevelScalar(data, path[0], value, tr)
	}
	if len(path) == 2 {
		return Set(data, path[0], path[1], value, tr)
	}
	want, err := values(data, tr)
	if err != nil {
		return nil, err
	}
	normPath := make([]string, len(path))
	matchKey := func(m map[string]any, target string) string {
		for k := range m {
			if strings.EqualFold(k, target) {
				return k
			}
		}
		return target
	}
	cur := want
	missing := false
	for i := 0; i < len(path)-1; i++ {
		k := matchKey(cur, path[i])
		normPath[i] = k
		raw, exists := cur[k]
		if !exists || raw == nil {
			if value == "" {
				return data, nil
			}
			next := map[string]any{}
			cur[k] = next
			cur = next
			missing = true
			continue
		}
		next, ok := raw.(map[string]any)
		if !ok {
			return nil, fmt.Errorf(tr.local("%s 应当是一组设置", "%s must be a group of settings"), strings.Join(normPath[:i+1], "."))
		}
		cur = next
	}
	leaf := matchKey(cur, path[len(path)-1])
	normPath[len(normPath)-1] = leaf
	if value == "" {
		if missing {
			return data, nil
		}
		if _, exists := cur[leaf]; !exists {
			return data, nil
		}
		delete(cur, leaf)
	} else {
		var v any
		if err := yaml.Unmarshal([]byte(value), &v); err != nil {
			return nil, err
		}
		cur[leaf] = v
	}

	out := safeEdit(func() []byte { return editPathTree(data, normPath, value) })
	if out != nil {
		if got, err := values(out, tr); err == nil && reflect.DeepEqual(got, want) {
			return out, nil
		}
	}
	return nil, errors.New(tr.local("无法自动修改这个文件，请手动编辑", "cannot edit this file, change it by hand"))
}

func editPathTree(data []byte, path []string, value string) []byte {
	var doc yaml.Node
	if len(bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")))) == 0 {
		if value == "" {
			return []byte{}
		}
		doc = yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}},
		}
	} else if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) == 0 {
		return nil
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil
	}
	node := root
	for i := 0; i < len(path)-1; i++ {
		_, next := child(node, path[i])
		if next == nil {
			if value == "" {
				return data
			}
			next = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: path[i]}, next)
		} else if next.Kind != yaml.MappingNode {
			if value == "" {
				return data
			}
			*next = yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		}
		node = next
	}
	leaf := path[len(path)-1]
	if value == "" {
		key, _ := child(node, leaf)
		if i := slices.Index(node.Content, key); i >= 0 {
			node.Content = slices.Delete(node.Content, i, i+2)
		}
	} else {
		var fresh yaml.Node
		if yaml.Unmarshal([]byte(value), &fresh) != nil || len(fresh.Content) == 0 {
			return nil
		}
		if _, existing := child(node, leaf); existing != nil {
			fresh.Content[0].LineComment = existing.LineComment
			*existing = *fresh.Content[0]
		} else {
			node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: leaf}, fresh.Content[0])
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if enc.Encode(&doc) != nil || enc.Close() != nil {
		return nil
	}
	return out.Bytes()
}
