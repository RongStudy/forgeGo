package config

import (
	"context"
	"errors"
	"io/fs"
	"net/textproto"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

const namedByteLimit = 256 << 10

var errSourceTooLarge = errors.New("configuration source exceeds size limit")
var sourceName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,62}$`)

// NamedFiles adds one nonrecursive directory to each ordinary config layer.
// Service files are flat patches mapped to Section.Map.<basename>. Map names
// a field that accepts a TOML table, unless Unavailable is set.
// Inherit names inheritable public tables; Flatten projects one public defaults table.
type NamedFiles struct {
	Section, Directory, Map, Flatten, Header string
	Inherit                                  []string
	Unavailable                              bool
}

type namedPatch struct {
	path string
	data map[string]any
}

func (l *Loader) scanNamed(ctx context.Context, s *Snapshot, root *os.Root, specs []NamedFiles, environment Environment) (map[string][]namedPatch, error) {
	layers := map[string][]namedPatch{}
	if len(specs) == 0 {
		return layers, nil
	}
	s.namedFiles = make(map[string]NamedFiles, len(specs))
	s.namedSources = make(map[string]map[string]map[string]any, len(specs))
	for _, spec := range specs {
		typ, ok := l.schemas[spec.Section]
		if !ok || !identifier.MatchString(spec.Directory) || !identifier.MatchString(spec.Map) || spec.Flatten != "" && !identifier.MatchString(spec.Flatten) || spec.Header != "" && !identifier.MatchString(spec.Header) {
			return nil, failure(ErrSchema, "named file sources", spec.Section, nil)
		}
		if !spec.Unavailable {
			field := schemaFields(typ)[spec.Map]
			for field != nil && field.Kind() == reflect.Pointer {
				field = field.Elem()
			}
			if field == nil {
				return nil, failure(ErrSchema, "named file sources", joinPath(spec.Section, spec.Map), nil)
			}
			switch field.Kind() {
			case reflect.Map, reflect.Struct, reflect.Interface:
			default:
				return nil, failure(ErrSchema, "named file sources", joinPath(spec.Section, spec.Map), nil)
			}
		}
		if _, ok := s.namedFiles[spec.Section]; ok {
			return nil, failure(ErrSchema, "named file sources", spec.Section, nil)
		}
		s.namedFiles[spec.Section] = spec
		s.namedSources[spec.Section] = map[string]map[string]any{}
		services := map[string]any{}
		if !spec.Unavailable {
			s.data[spec.Section].(map[string]any)[spec.Map] = services
		}
		for _, layer := range []string{"base", string(environment)} {
			path := filepath.Join(root.Name(), layer, spec.Directory)
			s.watchDirs = append(s.watchDirs, path)
			files, err := scanNamedLayer(ctx, root, layer, path, spec, services, s.namedSources[spec.Section])
			if err != nil {
				return nil, err
			}
			layers[layer] = append(layers[layer], files...)
		}
	}
	return layers, nil
}

func scanNamedLayer(ctx context.Context, root *os.Root, layer, path string, spec NamedFiles, services map[string]any, sources map[string]map[string]any) (patches []namedPatch, result error) {
	open := func(r *os.Root, name, path string) (*os.Root, error) {
		info, err := r.Lstat(name)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		if err != nil || !info.IsDir() {
			return nil, failure(ErrSource, path, spec.Section+"."+spec.Map, err)
		}
		d, err := checkedDir(info, func() (*os.Root, error) { return r.OpenRoot(name) })
		if err != nil {
			return nil, failure(ErrSource, path, spec.Section+"."+spec.Map, err)
		}
		return d, nil
	}
	parent, err := open(root, layer, filepath.Dir(path))
	if parent == nil {
		return nil, err
	}
	defer func() {
		if err := parent.Close(); err != nil && result == nil {
			patches, result = nil, failure(ErrSource, filepath.Dir(path), spec.Section+"."+spec.Map, err)
		}
	}()
	d, err := open(parent, spec.Directory, path)
	if d == nil {
		return nil, err
	}
	defer func() {
		if err := d.Close(); err != nil && result == nil {
			patches, result = nil, failure(ErrSource, path, spec.Section+"."+spec.Map, err)
		}
	}()
	entries, err := fs.ReadDir(d.FS(), ".")
	if err != nil {
		return nil, failure(ErrSource, path, spec.Section+"."+spec.Map, err)
	}
	var out []namedPatch
	for _, entry := range entries { // fs.ReadDir sorts by filename.
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file := entry.Name()
		ext := filepath.Ext(file)
		if !strings.EqualFold(ext, ".toml") {
			continue
		}
		p := filepath.Join(path, file)
		if spec.Unavailable {
			return nil, failure(ErrUnknownField, p, spec.Section+"."+spec.Map, nil)
		}
		name := strings.TrimSuffix(file, ext)
		prefix := spec.Section + "." + spec.Map + "." + name
		if ext != ".toml" || !sourceName.MatchString(name) || name == "default" {
			return nil, failure(ErrSource, p, spec.Section+"."+spec.Map, errors.New("invalid service source name"))
		}
		if !entry.Type().IsRegular() {
			return nil, failure(ErrSource, p, prefix, errSourceChanged)
		}
		if _, ok := services[name]; !ok {
			if len(services) >= 256 {
				return nil, failure(ErrSource, p, prefix, errors.New("too many named sources"))
			}
			services[name] = map[string]any{}
		}
		b, err := readSourceLimit(d, file, namedByteLimit)
		if err != nil {
			return nil, failure(ErrSource, p, prefix, err)
		}
		var patch map[string]any
		if err = toml.Unmarshal(b, &patch); err != nil {
			safe := failure(ErrSource, p, prefix, err)
			if x, ok := errors.AsType[*toml.DecodeError](err); ok {
				safe.Line, safe.Column = x.Position()
			}
			return nil, safe
		}
		if err = normalizeNamedHeaders(patch, p, prefix, spec.Header); err != nil {
			return nil, err
		}
		sources[p] = clone(patch).(map[string]any)
		out = append(out, namedPatch{p, nested(prefix, patch)})
	}
	return out, nil
}

func normalizeNamedHeaders(value any, source, path, key string) error {
	tab, ok := value.(map[string]any)
	if !ok || key == "" {
		return nil
	}
	from, ok := tab[key].(map[string]any)
	if !ok {
		return nil
	}
	into := make(map[string]any, len(from))
	for _, k := range sortedKeys(from) {
		canonical := textproto.CanonicalMIMEHeaderKey(k)
		if _, dup := into[canonical]; dup {
			return failure(ErrDecode, source, joinPath(path, key), errors.New("case-folded duplicate header"))
		}
		into[canonical] = from[k]
	}
	tab[key] = into
	return nil
}

func (l *Loader) prepareNamedLayer(s *Snapshot, values map[string]any, source string) error {
	for _, section := range sortedKeys(s.namedFiles) {
		spec := s.namedFiles[section]
		if spec.Unavailable {
			continue
		}
		tab, ok := values[section].(map[string]any)
		if !ok {
			continue
		}
		if err := normalizeNamedHeaders(tab, source, section, spec.Header); err != nil {
			return err
		}
		public := map[string]any{}
		if defaults, ok := tab[spec.Flatten].(map[string]any); ok {
			for k, v := range defaults {
				public[k] = clone(v)
			}
		}
		for _, k := range spec.Inherit {
			if v, ok := tab[k]; ok {
				public[k] = clone(v)
			}
		}
		named, valid := tab[spec.Map].(map[string]any)
		if tab[spec.Map] != nil && !valid {
			return failure(ErrDecode, source, joinPath(section, spec.Map), nil)
		}
		if named == nil {
			named = map[string]any{}
		}
		known := s.data[section].(map[string]any)[spec.Map].(map[string]any)
		for _, key := range sortedKeys(named) {
			if _, ok := known[key]; !ok {
				return failure(ErrUnknownField, source, section+"."+spec.Map+"."+key, nil)
			}
			if err := normalizeNamedHeaders(named[key], source, section+"."+spec.Map+"."+key, spec.Header); err != nil {
				return err
			}
		}
		if len(public) > 0 {
			for _, key := range sortedKeys(known) {
				p := clone(public).(map[string]any)
				if v, ok := named[key]; ok {
					delta, ok := v.(map[string]any)
					if !ok {
						continue
					}
					merge(p, delta, source, "", map[string]string{})
				}
				named[key] = p
			}
		}
		if len(named) > 0 {
			tab[spec.Map] = named
		}
	}
	return nil
}
