package config

import (
	"sort"
	"strings"
)

func sortedKeys[M ~map[string]V, V any](m M) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func clone(value any) any {
	switch v := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, item := range v {
			result[key] = clone(item)
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			result[i] = clone(item)
		}
		return result
	default:
		// The TOML decoder produces scalar values, immutable date/time structs,
		// maps, and []any. Programmatic inputs are normalized before this point.
		return value
	}
}

func merge(dst, src map[string]any, source, prefix string, origins map[string]string) {
	for _, key := range sortedKeys(src) {
		path := joinPath(prefix, key)
		incoming, table := src[key].(map[string]any)
		current, existing := dst[key].(map[string]any)
		if table && existing {
			origins[path] = source
			merge(current, incoming, source, path, origins)
			continue
		}
		for old := range origins {
			if old == path || strings.HasPrefix(old, path+".") {
				delete(origins, old)
			}
		}
		dst[key] = clone(src[key])
		origins[path] = source
		if table {
			recordOrigins(incoming, source, path, origins)
		}
	}
}

func recordOrigins(data map[string]any, source, prefix string, origins map[string]string) {
	for key, value := range data {
		path := joinPath(prefix, key)
		origins[path] = source
		if table, ok := value.(map[string]any); ok {
			recordOrigins(table, source, path, origins)
		}
	}
}

func joinPath(prefix, key string) string {
	if key == "" {
		return prefix
	}
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func nested(path string, value any) map[string]any {
	parts := strings.Split(path, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		value = map[string]any{parts[i]: value}
	}
	return value.(map[string]any)
}
