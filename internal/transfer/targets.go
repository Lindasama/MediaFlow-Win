package transfer

import (
	"errors"
	"mediaflow/internal/config"
	"mediaflow/internal/parser"
	"os"
	"path/filepath"
	"strings"
)

func (e *Engine) target(key string) string {
	if root := e.targets[key]; root != "" {
		return root
	}
	return e.root
}
func (e *Engine) rootFor(path string) string {
	for _, r := range e.targets {
		if parser.Within(r, path) {
			return r
		}
	}
	return e.root
}
func (e *Engine) scoped(path string) *Engine {
	n := *e
	n.root = e.rootFor(path)
	return &n
}
func (e *Engine) roots() []string {
	roots := []string{e.root}
	seen := map[string]bool{strings.ToLower(e.root): true}
	for _, k := range config.Collections {
		if p := e.targets[k]; p != "" && !seen[strings.ToLower(p)] {
			roots = append(roots, p)
			seen[strings.ToLower(p)] = true
		}
	}
	return roots
}
func (e *Engine) route(in input) string {
	name, _, _, err := e.names(in, "")
	if err != nil {
		return e.root
	}
	return e.target(filepath.Base(filepath.Dir(name)))
}

// Capacity is keyed by validated library roots and excludes configured headroom.
func (e *Engine) Capacity(roots map[string]bool) map[string]*uint64 {
	out := map[string]*uint64{}
	for _, root := range e.roots() {
		if !roots[root] {
			continue
		}
		available, err := (&Engine{root: root}).AvailableSpace()
		if err != nil {
			out[root] = nil
			continue
		}
		free := available - min(available, e.reserve)
		out[root] = &free
	}
	return out
}

func (e *Engine) setRule(in *input) error {
	if len(e.rules) == 0 {
		return nil
	}
	source, err := parser.ReadPath(in.source)
	if err != nil {
		return err
	}
	st, err := os.Stat(source)
	if err != nil {
		return err
	}
	rule := (config.Config{Rules: e.rules}).MatchRule(in.source, in.category, st.Size())
	if rule.Action == "ignore" {
		return errors.New("已命中忽略规则 " + rule.Name)
	}
	in.rule = rule
	return nil
}
