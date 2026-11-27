package forge

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

var moduleName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type entry struct {
	module         Module
	name           string
	spec           ConfigSpec
	enabled        bool
	deps, optional []string
}

func registry(modules []Module) ([]*entry, map[string]*entry, error) {
	ordered := make([]*entry, 0, len(modules))
	byName := make(map[string]*entry, len(modules))
	sections := map[string]bool{"app": true}
	for _, m := range modules {
		if isNil(m) {
			return nil, nil, ErrModuleInvalid
		}
		name := m.Name()
		if !moduleName.MatchString(name) {
			return nil, nil, fmt.Errorf("%w: module names must be lower snake case", ErrModuleInvalid)
		}
		if _, ok := byName[name]; ok {
			return nil, nil, fmt.Errorf("%w: %s", ErrModuleDuplicate, name)
		}
		e := &entry{module: m, name: name, enabled: true, deps: append([]string(nil), m.DependsOn()...)}
		if optional, ok := m.(OptionalDependencies); ok {
			e.optional = append([]string(nil), optional.OptionalDependsOn()...)
		}
		if configured, ok := m.(ConfiguredModule); ok {
			e.spec = configured.ConfigSpec()
			if !moduleName.MatchString(e.spec.Section) || e.spec.Schema == nil {
				return nil, nil, fmt.Errorf("%w: %s configuration schema", ErrModuleInvalid, name)
			}
			if sections[e.spec.Section] {
				return nil, nil, fmt.Errorf("%w: %s", ErrModuleDuplicate, e.spec.Section)
			}
			sections[e.spec.Section] = true
		}
		byName[name] = e
		ordered = append(ordered, e)
	}
	return ordered, byName, nil
}

func isNil(v any) bool {
	if v == nil {
		return true
	}
	x := reflect.ValueOf(v)
	switch x.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Map, reflect.Slice, reflect.Chan, reflect.Interface:
		return x.IsNil()
	}
	return false
}

// Resolve by dependency depth, retaining registration order in each layer.
// DFS computes depth and provides a path for missing dependencies/cycles.
func resolve(ordered []*entry, byName map[string]*entry) ([]*entry, error) {
	depth := make(map[string]int)
	visiting := make(map[string]bool)
	var stack []string
	maxDepth := 0
	var visit func(*entry) (int, error)
	visit = func(e *entry) (int, error) {
		if d, ok := depth[e.name]; ok {
			return d, nil
		}
		if visiting[e.name] {
			start := 0
			for stack[start] != e.name {
				start++
			}
			path := append(append([]string(nil), stack[start:]...), e.name)
			return 0, fmt.Errorf("%w: %s", ErrModuleCycle, strings.Join(path, " -> "))
		}
		visiting[e.name] = true
		stack = append(stack, e.name)
		d := 0
		for _, name := range e.deps {
			other := byName[name]
			if other == nil || !other.enabled {
				cause := ErrModuleNotRegistered
				if other != nil {
					cause = ErrModuleDisabled
				}
				return 0, fmt.Errorf("%w: %s needs %s: %w", ErrModuleDependencyMissing, e.name, name, cause)
			}
			level, err := visit(other)
			if err != nil {
				return 0, err
			}
			d = max(d, level+1)
		}
		for _, name := range e.optional {
			other := byName[name]
			if other == nil || !other.enabled {
				continue
			}
			level, err := visit(other)
			if err != nil {
				return 0, err
			}
			d = max(d, level+1)
		}
		stack = stack[:len(stack)-1]
		visiting[e.name] = false
		depth[e.name] = d
		return d, nil
	}
	for _, e := range ordered {
		if e.enabled {
			d, err := visit(e)
			if err != nil {
				return nil, err
			}
			maxDepth = max(maxDepth, d)
		}
	}
	layers := make([][]*entry, maxDepth+1)
	for _, e := range ordered {
		if e.enabled {
			layers[depth[e.name]] = append(layers[depth[e.name]], e)
		}
	}
	var result []*entry
	for _, layer := range layers {
		result = append(result, layer...)
	}
	return result, nil
}
