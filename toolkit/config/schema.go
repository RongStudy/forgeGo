package config

import (
	"fmt"
	"reflect"
	"strings"
)

// unknownField rejects non-canonical spellings before merging. The TOML
// decoder's case-insensitive fallback cannot be used to validate a case-sensitive
// snapshot map. Explicit map keys and interface values remain application-owned.
func unknownField(value any, typ reflect.Type, path string) string {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch v := value.(type) {
	case map[string]any:
		switch typ.Kind() {
		case reflect.Struct:
			fields := schemaFields(typ)
			for _, key := range sortedKeys(v) {
				field, ok := fields[key]
				if !ok {
					return joinPath(path, key)
				}
				if missing := unknownField(v[key], field, joinPath(path, key)); missing != "" {
					return missing
				}
			}
		case reflect.Map:
			for _, key := range sortedKeys(v) {
				if missing := unknownField(v[key], typ.Elem(), joinPath(path, key)); missing != "" {
					return missing
				}
			}
		}
	case []any:
		if typ.Kind() == reflect.Array || typ.Kind() == reflect.Slice {
			for _, item := range v {
				if missing := unknownField(item, typ.Elem(), path); missing != "" {
					return missing
				}
			}
		}
	}
	return ""
}

func schemaFields(typ reflect.Type) map[string]reflect.Type {
	fields := make(map[string]reflect.Type)
	_ = walkTOMLFields(typ, make(map[reflect.Type]bool), func(name string, typ reflect.Type) error {
		fields[name] = typ
		return nil
	}) // Schemas are checked before decoding or looking up fields.
	return fields
}

func walkTOMLFields(typ reflect.Type, embedded map[reflect.Type]bool, visit func(string, reflect.Type) error) error {
	if embedded[typ] {
		return fmt.Errorf("recursive embedding of %s", typ)
	}
	embedded[typ] = true
	defer delete(embedded, typ)
	for field := range typ.Fields() {
		if !field.Anonymous && !field.IsExported() {
			continue
		}
		tag := field.Tag.Get("toml")
		if tag == "-" {
			continue
		}
		key, _, _ := strings.Cut(tag, ",")
		if field.Anonymous && key == "" {
			child := field.Type
			if child.Kind() == reflect.Pointer {
				child = child.Elem()
			}
			if child.Kind() == reflect.Struct {
				if err := walkTOMLFields(child, embedded, visit); err != nil {
					return err
				}
			}
			continue
		}
		if key == "" {
			key = field.Name
		}
		if err := visit(key, field.Type); err != nil {
			return err
		}
	}
	return nil
}

// validateSchema rejects both duplicate exact tags and case-folding collisions:
// the TOML decoder indexes exact and lowercased names in the same map.
func validateSchema(typ reflect.Type, seen map[reflect.Type]bool) error {
	if seen[typ] {
		return nil
	}
	seen[typ] = true
	switch typ.Kind() {
	case reflect.Pointer:
		pointers := map[reflect.Type]bool{typ: true}
		for typ = typ.Elem(); typ.Kind() == reflect.Pointer; typ = typ.Elem() {
			if pointers[typ] {
				return fmt.Errorf("recursive pointer type %s", typ)
			}
			pointers[typ] = true
		}
		return validateSchema(typ, seen)
	case reflect.Array, reflect.Slice, reflect.Map:
		return validateSchema(typ.Elem(), seen)
	case reflect.Struct:
		folded := make(map[string]string)
		return walkTOMLFields(typ, make(map[reflect.Type]bool), func(name string, child reflect.Type) error {
			key := strings.ToLower(name)
			if previous, ok := folded[key]; ok {
				return fmt.Errorf("conflicting TOML fields %q and %q in %s", previous, name, typ)
			}
			folded[key] = name
			return validateSchema(child, seen)
		})
	}
	return nil
}

func acceptsBinding(typ reflect.Type, path string) bool {
	for name := range strings.SplitSeq(path, ".") {
		for typ.Kind() == reflect.Pointer {
			typ = typ.Elem()
		}
		switch typ.Kind() {
		case reflect.Interface:
			return true
		case reflect.Map:
			typ = typ.Elem()
		case reflect.Struct:
			typ = schemaFields(typ)[name]
			if typ == nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}
