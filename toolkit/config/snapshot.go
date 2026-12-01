package config

import (
	"encoding/json"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
)

// Snapshot is an immutable, validated configuration value. Use Loader.Load to
// construct one. Decode/Value return independent mutable copies, not internal
// maps. Diagnostics redact sensitive fields; explicit access returns real data.
type Snapshot struct {
	environment  Environment
	files        []string
	data         map[string]any
	origins      map[string]string
	sensitive    map[string]bool
	version      uint64
	owner        *Loader
	ready        *atomic.Bool
	namedFiles   map[string]NamedFiles
	namedSources map[string]map[string]map[string]any
	watchDirs    []string
}

// NamedWatchDirs lists bounded source directories, including ones not yet created.
func (s *Snapshot) NamedWatchDirs() []string { return append([]string(nil), s.watchDirs...) }

// NamedSourcesChanged reports semantic patch or membership changes, even when
// a higher layer hides them. It does not expose values or file contents.
func (s *Snapshot) NamedSourcesChanged(next *Snapshot) bool {
	return !equalSourceValue(s.namedSources, next.namedSources)
}

// OriginsChanged reports a change in the recorded source of a configuration
// key, even when the effective value and loaded files are unchanged.
func (s *Snapshot) OriginsChanged(next *Snapshot) bool {
	return !maps.Equal(s.origins, next.origins)
}

// equalSourceValue compares normalized source trees. Unlike reflect.DeepEqual
// it treats a NaN as unchanged at the same position, because independent loads
// of the same TOML file produce NaN values that are never ==.
func equalSourceValue(x, y any) bool {
	switch v := x.(type) {
	case float64:
		w, ok := y.(float64)
		return ok && (v == w || math.IsNaN(v) && math.IsNaN(w))
	case []any:
		w, ok := y.([]any)
		return ok && (v == nil) == (w == nil) && slices.EqualFunc(v, w, equalSourceValue)
	case map[string]any:
		w, ok := y.(map[string]any)
		return ok && (v == nil) == (w == nil) && maps.EqualFunc(v, w, equalSourceValue)
	case map[string]map[string]any:
		w, ok := y.(map[string]map[string]any)
		return ok && (v == nil) == (w == nil) && maps.EqualFunc(v, w, func(a, b map[string]any) bool { return equalSourceValue(a, b) })
	case map[string]map[string]map[string]any:
		w, ok := y.(map[string]map[string]map[string]any)
		return ok && (v == nil) == (w == nil) && maps.EqualFunc(v, w, func(a, b map[string]map[string]any) bool { return equalSourceValue(a, b) })
	default:
		return reflect.DeepEqual(x, y)
	}
}

// copySnapshot copies the public handle. All referenced data is frozen before
// publication; callers may replace their handle without touching another one.
func copySnapshot(s *Snapshot) *Snapshot {
	if s == nil {
		return nil
	}
	copy := *s
	return &copy
}

// Environment returns the explicitly selected environment.
func (s *Snapshot) Environment() Environment { return s.environment }

// Files returns an independent, deterministic list of absolute source filenames.
func (s *Snapshot) Files() []string { return append([]string(nil), s.files...) }

// Version returns the monotonically increasing successful-load version.
func (s *Snapshot) Version() uint64 { return s.version }

// Value reads an actual configuration value by dot-separated path. Maps and
// arrays are copied recursively. Do not log the result: it can contain secrets.
func (s *Snapshot) Value(key string) (any, bool) {
	value, ok := lookup(s.data, key)
	return clone(value), ok
}

// Source returns the winning source for a field, or its nearest defined parent.
// Sources contain filenames or logical layer names, never configuration values.
func (s *Snapshot) Source(key string) string {
	for key != "" {
		if source, ok := s.origins[key]; ok {
			return source
		}
		index := strings.LastIndexByte(key, '.')
		if index < 0 {
			break
		}
		key = key[:index]
	}
	return "configuration"
}

// Decode strictly decodes a section into a non-nil pointer to a struct. The
// destination is replaced only on success, so decoding cannot partially mutate
// it. This returns real values; lifecycle ownership and logging remain the
// caller's responsibility. Validation already ran during Load.
func (s *Snapshot) Decode(name string, dst any) error {
	table, ok := s.data[name].(map[string]any)
	if !ok {
		return failure(ErrSectionNotFound, "snapshot", name, nil)
	}
	value := reflect.ValueOf(dst)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() || value.Elem().Kind() != reflect.Struct {
		return failure(ErrSchema, "decode destination", name, nil)
	}
	typ := value.Elem().Type()
	if err := validateSchema(typ, make(map[reflect.Type]bool)); err != nil {
		return failure(ErrSchema, "decode destination", name, err)
	}
	if path := unknownField(table, typ, name); path != "" {
		return failure(ErrUnknownField, s.Source(path), path, nil)
	}
	copy := reflect.New(typ)
	if err := decodeTable(table, copy.Interface()); err != nil {
		safe := decodeFailure(table, typ, name, s.Source(name), err)
		if detail, ok := safe.(*Error); ok {
			detail.Source = s.Source(detail.Path)
		}
		return safe
	}
	value.Elem().Set(copy.Elem())
	return nil
}

// Redacted returns an independent map suitable for diagnostics. Built-in
// sensitive key names and explicitly configured SensitiveKeys are masked.
// It cannot detect a secret stored under an unrelated, non-sensitive name.
func (s Snapshot) Redacted() map[string]any {
	if s.data == nil {
		return map[string]any{}
	}
	return s.redact(s.data, "").(map[string]any)
}

func (s Snapshot) redact(value any, path string) any {
	if s.sensitive[strings.ToLower(path)] {
		return "[REDACTED]"
	}
	switch v := value.(type) {
	case map[string]any:
		result := make(map[string]any, len(v))
		for key, item := range v {
			if sensitiveName(key) {
				result[key] = "[REDACTED]"
			} else {
				result[key] = s.redact(item, joinPath(path, key))
			}
		}
		return result
	case []any:
		result := make([]any, len(v))
		for i, item := range v {
			result[i] = s.redact(item, path)
		}
		return result
	default:
		return value
	}
}

func sensitiveName(key string) bool {
	key = strings.ToLower(strings.NewReplacer("_", "", "-", "", ".", "").Replace(key))
	for _, name := range []string{"password", "passwd", "secret", "token", "cookie", "authorization", "dsn", "privatekey", "apikey", "credential"} {
		if strings.Contains(key, name) {
			return true
		}
	}
	return key == "pwd"
}

// MarshalJSON serializes a redacted diagnostic view, not raw configuration.
func (s Snapshot) MarshalJSON() ([]byte, error) { return json.Marshal(s.Redacted()) }

// String returns redacted JSON. For TOML-only values that JSON cannot encode
// (such as NaN), it returns a safe constant rather than any raw values.
func (s Snapshot) String() string {
	content, err := s.MarshalJSON()
	if err != nil {
		return "config.Snapshot(redacted diagnostic unavailable)"
	}
	return string(content)
}

// GoString keeps Go-syntax formatting redacted too.
func (s Snapshot) GoString() string { return s.String() }

// LogValue provides a redacted view to the standard structured logger.
func (s Snapshot) LogValue() slog.Value { return slog.AnyValue(s.Redacted()) }
