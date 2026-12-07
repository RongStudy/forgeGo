package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/pelletier/go-toml/v2"
)

var identifier = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
var pathComponent = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Loader owns immutable schemas and serializes loads to assign monotonically
// increasing versions. It creates no goroutines, watchers, or external clients.
// Construct it with NewLoader; its zero value is not usable.
type Loader struct {
	mu         sync.Mutex
	schemas    map[string]reflect.Type
	validators []Validator
	version    uint64
}

// NewLoader registers struct types by section name. A prototype may be a struct
// or pointer (including a typed nil pointer); only its type is retained. Values
// are not defaults: supply explicit defaults through LoadOptions instead.
// Fresh structs are decoded for every validation; prototypes are never mutated.
func NewLoader(schemas map[string]any, validators ...Validator) (*Loader, error) {
	if len(schemas) == 0 {
		return nil, failure(ErrSchema, "schemas", "", nil)
	}
	l := &Loader{schemas: make(map[string]reflect.Type, len(schemas))}
	for _, name := range sortedKeys(schemas) {
		typ := reflect.TypeOf(schemas[name])
		if typ != nil && typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		if !identifier.MatchString(name) || typ == nil || typ.Kind() != reflect.Struct {
			return nil, failure(ErrSchema, "schemas", name, nil)
		}
		if err := validateSchema(typ, make(map[reflect.Type]bool)); err != nil {
			detail := failure(ErrSchema, "schemas", name, err)
			detail.reason = err.Error() // Contains only programmer-declared types and field names.
			return nil, detail
		}
		l.schemas[name] = typ
	}
	for _, validator := range validators {
		if validator == nil {
			return nil, failure(ErrSchema, "validators", "", nil)
		}
		l.validators = append(l.validators, validator)
	}
	return l, nil
}

// Load reads base and exactly one environment, strictly checks every layer,
// validates the merged result, and returns a new snapshot. A failed load neither
// increments the version nor changes any previously returned snapshot.
// Filesystem reads are synchronous; cancellation is checked between operations.
func (l *Loader) Load(ctx context.Context, opts LoadOptions) (*Snapshot, error) {
	if l == nil || len(l.schemas) == 0 {
		return nil, failure(ErrSchema, "loader", "", nil)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !opts.Environment.valid() {
		return nil, failure(ErrEnvironment, "options", "environment", nil)
	}
	if opts.BaseDir == "" {
		return nil, failure(ErrSource, "options", "base_dir", nil)
	}
	root, err := filepath.Abs(opts.BaseDir)
	if err != nil {
		return nil, failure(ErrSource, opts.BaseDir, "", err)
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, failure(ErrSource, root, "", err)
	}
	if !info.IsDir() {
		return nil, failure(ErrSource, root, "", nil)
	}
	sourceRoot, err := checkedDir(info, func() (*os.Root, error) { return os.OpenRoot(root) })
	if err != nil {
		return nil, failure(ErrSource, root, "", err)
	}
	defer func() { _ = sourceRoot.Close() }() // Read-only directory handle.
	s := &Snapshot{
		environment: opts.Environment,
		data:        make(map[string]any, len(l.schemas)),
		origins:     make(map[string]string),
		sensitive:   make(map[string]bool),
		version:     l.version + 1,
		owner:       l,
		ready:       &atomic.Bool{},
	}
	for name := range l.schemas {
		s.data[name] = map[string]any{}
	}
	named, err := l.scanNamed(ctx, s, sourceRoot, opts.NamedFiles, opts.Environment)
	if err != nil {
		return nil, err
	}
	for _, path := range opts.SensitiveKeys {
		if !validPath(path) {
			return nil, failure(ErrSchema, "sensitive_keys", "", nil)
		}
		s.sensitive[strings.ToLower(path)] = true
	}
	if err := l.addMap(s, opts.Defaults, "defaults"); err != nil {
		return nil, err
	}
	for _, dir := range []string{"base", string(opts.Environment)} {
		if err := l.readDir(ctx, s, sourceRoot, dir); err != nil {
			return nil, err
		}
		for _, file := range named[dir] {
			if err := l.addLayer(s, file.data, file.path); err != nil {
				return nil, err
			}
			s.files = append(s.files, file.path)
		}
	}
	if err := l.applyEnv(ctx, s, opts.Env); err != nil {
		return nil, err
	}
	if err := l.addMap(s, opts.Overrides, "overrides"); err != nil {
		return nil, err
	}
	for _, name := range sortedKeys(l.schemas) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		dst := reflect.New(l.schemas[name]).Interface()
		if err := s.Decode(name, dst); err != nil {
			return nil, err
		}
		if validator, ok := dst.(Validatable); ok {
			if err := validator.Validate(); err != nil {
				return nil, s.validationError(name, err)
			}
		}
	}
	for _, validator := range l.validators {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := validator(ctx, copySnapshot(s)); err != nil {
			return nil, s.validationError("", err)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	l.version = s.version
	s.ready.Store(true)
	return s, nil
}

func (l *Loader) readDir(ctx context.Context, s *Snapshot, root *os.Root, name string) (result error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir := filepath.Join(root.Name(), name)
	info, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return failure(ErrSource, dir, "", err)
	}
	if !info.IsDir() {
		return failure(ErrSource, dir, "", nil)
	}
	source, err := checkedDir(info, func() (*os.Root, error) { return root.OpenRoot(name) })
	if err != nil {
		return failure(ErrSource, dir, "", err)
	}
	defer func() {
		if err := source.Close(); err != nil && result == nil {
			result = failure(ErrSource, dir, "", err)
		}
	}()
	entries, err := fs.ReadDir(source.FS(), ".")
	if err != nil {
		return failure(ErrSource, dir, "", err)
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		ext := filepath.Ext(entry.Name())
		if entry.IsDir() {
			// A public file for a named section must be a regular file.
			// Leave unrelated directories to their own source scanners.
			if _, named := s.namedFiles[strings.TrimSuffix(entry.Name(), ext)]; !named || !strings.EqualFold(ext, ".toml") {
				continue
			}
		}
		switch {
		case ext == ".toml":
		case strings.EqualFold(ext, ".toml"):
			// Silently skipping "redis.TOML" would leave production running with
			// defaults. Reject it, consistently with named service sources.
			return failure(ErrSource, filepath.Join(dir, entry.Name()), strings.TrimSuffix(entry.Name(), ext), errors.New("configuration file extension must be lowercase .toml"))
		default:
			continue
		}
		path := filepath.Join(dir, entry.Name())
		name := strings.TrimSuffix(entry.Name(), ".toml")
		if _, ok := l.schemas[name]; !ok {
			return failure(ErrUnknownField, path, name, nil)
		}
		// Do not permit symlinked files to silently import another environment.
		if !entry.Type().IsRegular() {
			return failure(ErrSource, path, name, nil)
		}
		limit := int64(0)
		if _, ok := s.namedFiles[name]; ok {
			limit = namedByteLimit
		}
		content, err := readSourceLimit(source, entry.Name(), limit)
		if err != nil {
			return failure(ErrSource, path, name, err)
		}
		var values map[string]any
		if err := toml.Unmarshal(content, &values); err != nil {
			safe := failure(ErrSource, path, name, err)
			var decode *toml.DecodeError
			if errors.As(err, &decode) {
				safe.Line, safe.Column = decode.Position()
			}
			return safe
		}
		for _, section := range sortedKeys(values) {
			if section != name {
				return failure(ErrUnknownField, path, section, nil)
			}
		}
		if spec, ok := s.namedFiles[name]; ok {
			if spec.Unavailable {
				if tab, ok := values[name].(map[string]any); ok {
					if _, exists := tab[spec.Map]; exists {
						return failure(ErrUnknownField, path, name+"."+spec.Map, nil)
					}
				}
			}
			if tab, ok := values[name].(map[string]any); ok {
				if _, exists := tab[spec.Map]; exists {
					return failure(ErrUnknownField, path, name+"."+spec.Map, nil)
				}
			}
			if err := normalizeNamedHeaders(values[name], path, name, spec.Header); err != nil {
				return err
			}
			s.namedSources[name][path] = clone(values).(map[string]any)
		}
		if err := l.addLayer(s, values, path); err != nil {
			return err
		}
		s.files = append(s.files, path)
	}
	return nil
}

func checkedDir(expected os.FileInfo, open func() (*os.Root, error)) (*os.Root, error) {
	root, err := open()
	if err != nil {
		return nil, err
	}
	actual, err := root.Stat(".")
	if err == nil && os.SameFile(expected, actual) {
		return root, nil
	}
	_ = root.Close()
	if err == nil {
		err = errSourceChanged
	}
	return nil, err
}

var errSourceChanged = errors.New("configuration source is not a regular, unchanged entry")

func readSourceLimit(root *os.Root, name string, limit int64) (content []byte, result error) {
	before, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() {
		return nil, errSourceChanged
	}
	f, err := openSource(root, name)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err := f.Close(); err != nil {
			content, result = nil, errors.Join(result, err)
		}
	}()
	actual, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(before, actual) {
		return nil, errSourceChanged
	}
	if limit == 0 {
		return io.ReadAll(f)
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if int64(len(b)) > limit {
		return nil, errSourceTooLarge
	}
	return b, err
}

func (l *Loader) addMap(s *Snapshot, values map[string]any, source string) error {
	if len(values) == 0 {
		return nil
	}
	// A TOML round-trip both checks types and takes ownership of mutable input.
	if invalidInput(reflect.ValueOf(values), 0) {
		return failure(ErrSchema, source, "", nil)
	}
	content, err := toml.Marshal(values)
	if err != nil {
		return failure(ErrSchema, source, "", err)
	}
	var normalized map[string]any
	if err := toml.Unmarshal(content, &normalized); err != nil {
		return failure(ErrSchema, source, "", err)
	}
	return l.addLayer(s, normalized, source)
}

func (l *Loader) addLayer(s *Snapshot, values map[string]any, source string) error {
	if err := l.prepareNamedLayer(s, values, source); err != nil {
		return err
	}
	for _, name := range sortedKeys(values) {
		typ, ok := l.schemas[name]
		if !ok {
			return failure(ErrUnknownField, source, name, nil)
		}
		table, ok := values[name].(map[string]any)
		if !ok {
			return failure(ErrDecode, source, name, nil)
		}
		if field := unknownField(table, typ, name); field != "" {
			return failure(ErrUnknownField, source, field, nil)
		}
		if err := decodeTable(table, reflect.New(typ).Interface()); err != nil {
			return decodeFailure(table, typ, name, source, err)
		}
	}
	merge(s.data, values, source, "", s.origins)
	return nil
}

func decodeTable(table map[string]any, dst any) error {
	content, err := toml.Marshal(table)
	if err != nil {
		return err
	}
	return toml.NewDecoder(bytes.NewReader(content)).DisallowUnknownFields().Decode(dst)
}

func decodeFailure(table map[string]any, typ reflect.Type, section, source string, err error) *Error {
	var unknown *toml.StrictMissingError
	if errors.As(err, &unknown) && len(unknown.Errors) > 0 {
		path := joinPath(section, strings.Join(unknown.Errors[0].Key(), "."))
		return failure(ErrUnknownField, source, path, err)
	}
	path := section
	// DecodeError does not expose a key for type errors. Isolate a failing
	// field using the same strict decoder, without including its value in errors.
	for _, leaf := range leafPaths(table, "") {
		value, _ := lookup(table, leaf)
		if decodeTable(nested(leaf, value), reflect.New(typ).Interface()) != nil {
			path = joinPath(section, leaf)
			break
		}
	}
	return failure(ErrDecode, source, path, err)
}

func leafPaths(data map[string]any, prefix string) []string {
	var paths []string
	for _, key := range sortedKeys(data) {
		path := joinPath(prefix, key)
		if table, ok := data[key].(map[string]any); ok && len(table) > 0 {
			paths = append(paths, leafPaths(table, path)...)
		} else {
			paths = append(paths, path)
		}
	}
	return paths
}

func lookup(data map[string]any, key string) (any, bool) {
	var current any = data
	for _, part := range strings.Split(key, ".") {
		table, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = table[part]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

func invalidInput(v reflect.Value, depth int) bool {
	// Bound recursion before handing programmatic values to the TOML encoder.
	// This rejects cyclic maps/slices/pointers instead of overflowing the stack.
	if depth > 64 || !v.IsValid() {
		return true
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		return v.IsNil() || invalidInput(v.Elem(), depth+1)
	case reflect.Map:
		if v.IsNil() {
			return true
		}
		iter := v.MapRange()
		for iter.Next() {
			if invalidInput(iter.Value(), depth+1) {
				return true
			}
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			if invalidInput(v.Index(i), depth+1) {
				return true
			}
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			field := v.Type().Field(i)
			if field.PkgPath == "" && field.Tag.Get("toml") != "-" && invalidInput(v.Field(i), depth+1) {
				return true
			}
		}
	}
	return false
}

func (s *Snapshot) validationError(section string, cause error) error {
	path := section
	var field *FieldError
	if errors.As(cause, &field) {
		path = joinPath(section, field.Field)
	}
	err := failure(ErrValidation, s.Source(path), path, cause)
	if field != nil {
		err.reason = field.Reason
	}
	return err
}

func validPath(key string) bool {
	for _, part := range strings.Split(key, ".") {
		if !pathComponent.MatchString(part) {
			return false
		}
	}
	return true
}

// String returns a safe loader description without schema prototype values.
func (l *Loader) String() string {
	if l == nil {
		return "config.Loader(nil)"
	}
	return fmt.Sprintf("config.Loader(sections=%v)", sortedKeys(l.schemas))
}
