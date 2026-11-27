package config

import (
	"context"
	"net/textproto"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func (l *Loader) applyEnv(ctx context.Context, s *Snapshot, bindings []EnvBinding) error {
	ordered := append([]EnvBinding(nil), bindings...)
	named := func(key string) bool {
		section, rest, _ := strings.Cut(key, ".")
		spec, ok := s.namedFiles[section]
		return ok && strings.HasPrefix(rest, spec.Map+".")
	}
	sort.Slice(ordered, func(i, j int) bool {
		if named(ordered[i].Key) != named(ordered[j].Key) {
			return !named(ordered[i].Key)
		}
		return ordered[i].Name < ordered[j].Name
	})
	seenKeys := make(map[string]bool)
	seenNames := make(map[string]bool)
	for _, binding := range ordered {
		if err := ctx.Err(); err != nil {
			return err
		}
		keyID := envBindingKey(s, binding.Key)
		if binding.Name == "" || strings.ContainsAny(binding.Name, "=\x00") ||
			!validPath(binding.Key) || !strings.Contains(binding.Key, ".") ||
			seenKeys[keyID] || seenNames[binding.Name] {
			return failure(ErrSchema, "environment bindings", binding.Key, nil)
		}
		seenKeys[keyID], seenNames[binding.Name] = true, true
		section, key, _ := strings.Cut(binding.Key, ".")
		typ, ok := l.schemas[section]
		if !ok {
			return failure(ErrUnknownField, "env:"+binding.Name, binding.Key, nil)
		}
		if !acceptsBinding(typ, key) {
			return failure(ErrUnknownField, "env:"+binding.Name, binding.Key, nil)
		}
		raw, exists := os.LookupEnv(binding.Name)
		if !exists {
			continue
		}
		values := nested(binding.Key, raw)
		table := values[section].(map[string]any)
		// Prefer strings when the schema accepts them. In particular, passwords
		// such as "true" and "123" remain strings and empty strings are preserved.
		if err := decodeTable(table, reflect.New(typ).Interface()); err != nil {
			var parsed map[string]any
			if err := toml.Unmarshal([]byte("value = "+raw), &parsed); err != nil || len(parsed) != 1 {
				return failure(ErrDecode, "env:"+binding.Name, binding.Key, err)
			}
			value, ok := parsed["value"]
			if !ok {
				return failure(ErrDecode, "env:"+binding.Name, binding.Key, nil)
			}
			values = nested(binding.Key, value)
		}
		if err := l.addLayer(s, values, "env:"+binding.Name); err != nil {
			return err
		}
	}
	return nil
}

// Only maps marked as HTTP headers have case-insensitive keys. In particular,
// a public header and a service override remain different logical destinations.
func envBindingKey(s *Snapshot, path string) string {
	section, _, _ := strings.Cut(path, ".")
	spec, ok := s.namedFiles[section]
	if !ok || spec.Header == "" || spec.Unavailable {
		return path
	}
	parts := strings.SplitN(path, ".", 6)
	if (len(parts) == 3 && parts[1] == spec.Header) ||
		(len(parts) == 5 && parts[1] == spec.Map && parts[3] == spec.Header) {
		last := len(parts) - 1
		return path[:len(path)-len(parts[last])] + textproto.CanonicalMIMEHeaderKey(parts[last])
	}
	return path
}
