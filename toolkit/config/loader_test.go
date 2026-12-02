package config_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/RongStudy/forgeGo/toolkit/config"
)

type appConfig struct {
	Name     string            `toml:"name"`
	Workers  int               `toml:"workers"`
	Debug    bool              `toml:"debug"`
	Timeout  string            `toml:"timeout"`
	Tags     []string          `toml:"tags"`
	Items    []itemConfig      `toml:"items"`
	Labels   map[string]string `toml:"labels"`
	Nested   nestedConfig      `toml:"nested"`
	Password string            `toml:"password"`
	APIKey   string            `toml:"api_key"`
	Opaque   string            `toml:"opaque"`
	Meta     map[string]any    `toml:"meta"`
}

type nestedConfig struct {
	Count int    `toml:"count"`
	Label string `toml:"label"`
}

type itemConfig struct {
	Name  string `toml:"name"`
	Token string `toml:"token"`
}

func (c *appConfig) Validate() error {
	if c.Name == "" {
		return &config.FieldError{Field: "name", Reason: "is required"}
	}
	if c.Workers < 0 {
		return &config.FieldError{Field: "workers", Reason: "must be non-negative"}
	}
	return nil
}

type databaseConfig struct {
	Enabled  bool   `toml:"enabled"`
	DSN      string `toml:"dsn"`
	Password string `toml:"password"`
}

func (c *databaseConfig) Validate() error {
	if c.Enabled && c.DSN == "" {
		return &config.FieldError{Field: "dsn", Reason: "is required when enabled"}
	}
	return nil
}

func newLoader(t *testing.T, validators ...config.Validator) *config.Loader {
	t.Helper()
	l, err := config.NewLoader(map[string]any{
		"app": (*appConfig)(nil), "database": databaseConfig{},
	}, validators...)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func options(t *testing.T) config.LoadOptions {
	t.Helper()
	return config.LoadOptions{
		BaseDir: t.TempDir(), Environment: config.Test,
		Defaults: map[string]any{"app": map[string]any{"name": "defaults", "workers": 1}},
	}
}

func writeFile(t *testing.T, root, name, text string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func load(t *testing.T, l *config.Loader, opts config.LoadOptions) *config.Snapshot {
	t.Helper()
	s, err := l.Load(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func decodeApp(t *testing.T, s *config.Snapshot) appConfig {
	t.Helper()
	var c appConfig
	if err := s.Decode("app", &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLoadPrecedenceAndRecursiveMerge(t *testing.T) {
	l, opts := newLoader(t), options(t)
	base := writeFile(t, opts.BaseDir, "base/app.toml", `[app]
name = "base"
workers = 2
tags = ["base", "second"]
[app.nested]
count = 7
label = "base-label"
`)
	db := writeFile(t, opts.BaseDir, "base/database.toml", "[database]\nenabled = false\n")
	test := writeFile(t, opts.BaseDir, "test/app.toml", `[app]
name = "overlay"
workers = 3
tags = ["overlay"]
[app.nested]
label = "overlay-label"
`)
	t.Setenv("FORGE_TEST_NAME", "environment")
	t.Setenv("FORGE_TEST_WORKERS", "4")
	t.Setenv("FORGE_UNBOUND_NAME", "must-not-be-imported")
	opts.Env = []config.EnvBinding{
		{Name: "FORGE_TEST_WORKERS", Key: "app.workers"},
		{Name: "FORGE_TEST_NAME", Key: "app.name"},
	}
	s := load(t, l, opts)
	c := decodeApp(t, s)
	if c.Name != "environment" || c.Workers != 4 || c.Nested.Count != 7 || c.Nested.Label != "overlay-label" || !reflect.DeepEqual(c.Tags, []string{"overlay"}) {
		t.Fatalf("precedence/merge: %+v", c)
	}
	if !reflect.DeepEqual(s.Files(), []string{base, db, test}) {
		t.Fatalf("files not deterministic: %v", s.Files())
	}
	if s.Source("app.workers") != "env:FORGE_TEST_WORKERS" || s.Source("app.nested.count") != base {
		t.Fatalf("unexpected sources: %s / %s", s.Source("app.workers"), s.Source("app.nested.count"))
	}
	opts.Overrides = map[string]any{"app": map[string]any{"name": "override", "workers": 5}}
	next := load(t, l, opts)
	if got := decodeApp(t, next); got.Name != "override" || got.Workers != 5 || next.Source("app.workers") != "overrides" {
		t.Fatalf("override did not win: %+v", got)
	}
	if s.Version() != 1 || next.Version() != 2 || s.Environment() != config.Test || decodeApp(t, s).Name != "environment" {
		t.Fatal("load changed old snapshot or version")
	}
}

func FuzzLoadLayerMerge(f *testing.F) {
	for envShape := range 4 {
		for overrideShape := range 4 {
			f.Add(uint8(envShape), uint8(overrideShape), int64(11), int64(22), int64(33))
		}
	}
	f.Fuzz(func(t *testing.T, envShape, overrideShape uint8, baseValue, envValue, overrideValue int64) {
		l, opts := newLoader(t), options(t)
		opts.Defaults["app"].(map[string]any)["meta"] = map[string]any{
			"service":        map[string]any{"keep": true, "labels": []string{"default"}},
			"service_backup": map[string]any{"keep": true},
		}
		base := writeFile(t, opts.BaseDir, "base/app.toml", fmt.Sprintf("[app.meta.service]\nvalue = %d\nlabels = ['base', 'extra']\n", baseValue))
		const service = "app.meta.service"
		var wantValue any = map[string]any{"value": baseValue, "keep": true, "labels": []any{"base", "extra"}}
		wantSource, leafSource, keepSource := base, base, "defaults"
		switch envShape % 4 {
		case 1:
			env := writeFile(t, opts.BaseDir, "test/app.toml", fmt.Sprintf("[app.meta.service]\nvalue = %d\nlabels = []\n", envValue))
			wantValue = map[string]any{"value": envValue, "keep": true, "labels": []any{}}
			wantSource, leafSource = env, env
		case 2:
			env := writeFile(t, opts.BaseDir, "test/app.toml", "[app.meta]\nservice = []\n")
			wantValue, wantSource, leafSource, keepSource = []any{}, env, env, env
		case 3:
			env := writeFile(t, opts.BaseDir, "test/app.toml", fmt.Sprintf("[app.meta]\nservice = %d\n", envValue))
			wantValue, wantSource, leafSource, keepSource = envValue, env, env, env
		}
		var override any
		switch overrideShape % 4 {
		case 1:
			override = map[string]any{"value": overrideValue}
			table, ok := wantValue.(map[string]any)
			if !ok {
				table = map[string]any{}
				keepSource = "overrides"
			}
			table["value"] = overrideValue
			wantValue, wantSource, leafSource = table, "overrides", "overrides"
		case 2:
			override = []string{"override"}
			wantValue, wantSource, leafSource, keepSource = []any{"override"}, "overrides", "overrides", "overrides"
		case 3:
			override = overrideValue
			wantValue, wantSource, leafSource, keepSource = overrideValue, "overrides", "overrides", "overrides"
		}
		if override != nil {
			opts.Overrides = map[string]any{"app": map[string]any{"meta": map[string]any{"service": override}}}
		}
		s := load(t, l, opts)
		if got, ok := s.Value(service); !ok || !reflect.DeepEqual(got, wantValue) {
			t.Fatalf("merged %s = %#v, want %#v", service, got, wantValue)
		}
		for path, want := range map[string]string{
			service: wantSource, service + ".value": leafSource, service + ".keep": keepSource,
			"app.meta.service_backup.keep": "defaults",
		} {
			if got := s.Source(path); got != want {
				t.Errorf("source of %s = %q, want %q", path, got, want)
			}
		}
	})
}

func TestEnvironmentIsolation(t *testing.T) {
	opts, l := options(t), newLoader(t)
	writeFile(t, opts.BaseDir, "base/app.toml", "[app]\nname='base'\n")
	writeFile(t, opts.BaseDir, "development/app.toml", "[app]\nname='development'\n")
	writeFile(t, opts.BaseDir, "test/app.toml", "[app]\nname='test'\n")
	writeFile(t, opts.BaseDir, "production/app.toml", "[app]\nname='production'\n")
	for _, environment := range []config.Environment{config.Development, config.Test, config.Production} {
		opts.Environment = environment
		s := load(t, l, opts)
		if decodeApp(t, s).Name != string(environment) {
			t.Fatal("read another environment")
		}
		for _, file := range s.Files() {
			if strings.Contains(file, "development") && environment != config.Development {
				t.Fatal("environment leakage")
			}
		}
	}
	if err := os.Remove(filepath.Join(opts.BaseDir, "production", "app.toml")); err != nil {
		t.Fatal(err)
	}
	opts.Environment = config.Production
	if got := decodeApp(t, load(t, l, opts)).Name; got != "base" {
		t.Fatalf("missing production must never fall back to development: %s", got)
	}
	for _, invalid := range []config.Environment{"", "staging", "../development", "/development"} {
		opts.Environment = invalid
		if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrEnvironment) {
			t.Fatalf("invalid environment %q: %v", invalid, err)
		}
	}
}

func TestSourceErrorsAndUnknownFields(t *testing.T) {
	tests := []struct {
		name, file, content, field string
		kind                       error
	}{
		{"unknown field", "app", "[app]\nnaem='secret'\n", "app.naem", config.ErrUnknownField},
		{"case alias", "app", "[app]\nWorkers=2\n", "app.Workers", config.ErrUnknownField},
		{"case alias in array", "app", "[[app.items]]\nName='item'\n", "app.items.Name", config.ErrUnknownField},
		{"nested unknown", "app", "[app.nested]\ncounnt=1\n", "app.nested.counnt", config.ErrUnknownField},
		{"foreign domain", "app", "[database]\nenabled=false\n", "database", config.ErrUnknownField},
		{"unknown domain file", "rogue", "[rogue]\nvalue=1\n", "rogue", config.ErrUnknownField},
		{"no domain table", "app", "name='secret'\n", "name", config.ErrUnknownField},
		{"scalar section", "app", "app='secret'\n", "app", config.ErrDecode},
		{"type mismatch", "app", "[app]\nworkers='secret'\n", "app.workers", config.ErrDecode},
		{"nested type mismatch", "app", "[app.nested]\ncount='secret'\n", "app.nested.count", config.ErrDecode},
		{"invalid TOML", "app", "[app]\nname=\"secret\n", "app", config.ErrSource},
		{"duplicate key", "app", "[app]\nname='secret'\nname='again'\n", "app", config.ErrSource},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			l, opts := newLoader(t), options(t)
			file := writeFile(t, opts.BaseDir, "base/"+tc.file+".toml", tc.content)
			// Higher-priority input must not hide invalid lower-priority fields.
			opts.Overrides = map[string]any{"app": map[string]any{"workers": 10}}
			_, err := l.Load(context.Background(), opts)
			if !errors.Is(err, tc.kind) {
				t.Fatalf("want %v, got %v", tc.kind, err)
			}
			var detail *config.Error
			if !errors.As(err, &detail) || detail.Source != file || detail.Path != tc.field {
				t.Fatalf("missing source/field path: %#v", err)
			}
			for _, rendered := range []string{fmt.Sprint(err), fmt.Sprintf("%+v", err), fmt.Sprintf("%#v", err), fmt.Sprintf("%#v", *detail)} {
				if strings.Contains(rendered, "secret") {
					t.Fatalf("secret leaked: %s", rendered)
				}
			}
			if tc.name == "invalid TOML" && (detail.Line < 1 || detail.Column < 1) {
				t.Fatalf("missing TOML syntax position: %v", err)
			}
		})
	}
}

// A wrong-case extension must fail loudly: ignoring "app.TOML" would silently
// run with defaults. Unrelated extensions and hidden files remain ignored.
func TestWrongCaseTOMLExtensionIsRejected(t *testing.T) {
	l, opts := newLoader(t), options(t)
	file := writeFile(t, opts.BaseDir, "base/app.TOML", "[app]\nworkers=3\n")
	_, err := l.Load(context.Background(), opts)
	var detail *config.Error
	if !errors.Is(err, config.ErrSource) || !errors.As(err, &detail) || detail.Source != file {
		t.Fatalf("want source error for %s, got %v", file, err)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	writeFile(t, opts.BaseDir, "base/notes.txt", "ignored")
	writeFile(t, opts.BaseDir, "base/.app.TOML", "ignored")
	if _, err := l.Load(context.Background(), opts); err != nil {
		t.Fatalf("unrelated files must stay ignored: %v", err)
	}
}

func TestMapKeysKeepTheirCase(t *testing.T) {
	l, opts := newLoader(t), options(t)
	file := writeFile(t, opts.BaseDir, "test/app.toml", "[app.labels]\nTeamA='first'\nteama='second'\n")
	s := load(t, l, opts)
	c := decodeApp(t, s)
	if len(c.Labels) != 2 || c.Labels["TeamA"] != "first" || c.Labels["teama"] != "second" || s.Source("app.labels.TeamA") != file {
		t.Fatal("explicit map keys were folded", c.Labels)
	}
}

func TestConflictingSchemaFields(t *testing.T) {
	type embeddedFields struct {
		First string `toml:"mode"`
	}
	type ambiguous struct {
		embeddedFields
		Second string `toml:"Mode"`
	}
	type duplicate struct {
		embeddedFields
		Second string `toml:"mode"`
	}
	for _, schema := range []any{ambiguous{}, duplicate{}, struct{ Values map[string][]*ambiguous }{}} {
		if _, err := config.NewLoader(map[string]any{"app": schema}); !errors.Is(err, config.ErrSchema) || !strings.Contains(err.Error(), "conflicting TOML fields") {
			t.Fatalf("accepted conflicting schema %T: %v", schema, err)
		}
	}
	l, err := config.NewLoader(map[string]any{"app": embeddedFields{}})
	if err != nil {
		t.Fatal(err)
	}
	opts := options(t)
	opts.Defaults = map[string]any{"app": map[string]any{"mode": "valid"}}
	s := load(t, l, opts)
	var dst ambiguous
	if err := s.Decode("app", &dst); !errors.Is(err, config.ErrSchema) {
		t.Fatal("accepted ambiguous decode destination", err)
	}
}

func TestEnvBindingUsesCanonicalFieldSpelling(t *testing.T) {
	type settings struct {
		Name   string
		Labels map[string]string `toml:"labels"`
	}
	loader, err := config.NewLoader(map[string]any{"app": settings{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FORGE_FIXTURE_NAME", "environment")
	t.Setenv("FORGE_FIXTURE_LABEL", "map-value")
	opts := options(t)
	opts.Defaults = map[string]any{"app": map[string]any{"Name": "default"}}
	opts.Env = []config.EnvBinding{{Name: "FORGE_FIXTURE_NAME", Key: "app.Name"}, {Name: "FORGE_FIXTURE_LABEL", Key: "app.labels.Team-A"}}
	s := load(t, loader, opts)
	var got settings
	if err := s.Decode("app", &got); err != nil || got.Name != "environment" || got.Labels["Team-A"] != "map-value" {
		t.Fatal(got, err)
	}
	if got, ok := s.Value("app.Name"); !ok || got != "environment" || s.Source("app.Name") != "env:FORGE_FIXTURE_NAME" {
		t.Fatal(got, ok)
	}
	opts.Env[0].Key = "app.name"
	if _, err := loader.Load(t.Context(), opts); !errors.Is(err, config.ErrUnknownField) {
		t.Fatal("accepted non-canonical alias", err)
	}
}

func TestRequiredAndCrossSectionValidation(t *testing.T) {
	l, opts := newLoader(t), options(t)
	opts.Defaults = nil
	if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrValidation) || !strings.Contains(err.Error(), "app.name") {
		t.Fatalf("missing required field: %v", err)
	}
	opts.Defaults = map[string]any{"app": map[string]any{"name": "test", "workers": -1}}
	if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrValidation) || !strings.Contains(err.Error(), "app.workers") {
		t.Fatalf("invalid field: %v", err)
	}
	opts.Defaults = map[string]any{"app": map[string]any{"name": "test"}}
	file := writeFile(t, opts.BaseDir, "test/database.toml", "[database]\nenabled=true\n")
	if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrValidation) || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), "database.dsn") {
		t.Fatalf("conditional required field: %v", err)
	}
	opts.Overrides = map[string]any{"database": map[string]any{"dsn": "private-dsn"}}
	cross := newLoader(t, func(ctx context.Context, s *config.Snapshot) error {
		if _, err := config.NewStore(s); !errors.Is(err, config.ErrSnapshot) {
			t.Fatalf("unvalidated candidate could be published: %v", err)
		}
		return &config.FieldError{Field: "database.dsn", Reason: "incompatible with app policy"}
	})
	if _, err := cross.Load(context.Background(), opts); !errors.Is(err, config.ErrValidation) || !strings.Contains(err.Error(), "overrides") || strings.Contains(err.Error(), "private-dsn") {
		t.Fatalf("cross-section error not safe: %v", err)
	}
	unsafeValidator := newLoader(t, func(context.Context, *config.Snapshot) error {
		return errors.New("unsafe-private-dsn")
	})
	if _, err := unsafeValidator.Load(context.Background(), opts); !errors.Is(err, config.ErrValidation) || strings.Contains(err.Error(), "unsafe-private-dsn") {
		t.Fatalf("raw validator error leaked: %v", err)
	}
	// Previous failures must not consume versions.
	if load(t, l, opts).Version() != 1 {
		t.Fatal("failed loads consumed versions")
	}
}

func TestExplicitEnvironmentBindings(t *testing.T) {
	l, opts := newLoader(t), options(t)
	t.Setenv("FORGE_TEST_NAME", "123")
	t.Setenv("FORGE_TEST_PASSWORD", "true")
	t.Setenv("FORGE_TEST_DEBUG", "true")
	t.Setenv("FORGE_TEST_WORKERS", "9")
	t.Setenv("FORGE_TEST_TAGS", `["a", "b"]`)
	t.Setenv("FORGE_TEST_TIMEOUT", "5s")
	t.Setenv("FORGE_TEST_LABEL", "")
	opts.Env = []config.EnvBinding{
		{Name: "FORGE_TEST_NAME", Key: "app.name"},
		{Name: "FORGE_TEST_PASSWORD", Key: "app.password"},
		{Name: "FORGE_TEST_DEBUG", Key: "app.debug"},
		{Name: "FORGE_TEST_WORKERS", Key: "app.workers"},
		{Name: "FORGE_TEST_TAGS", Key: "app.tags"},
		{Name: "FORGE_TEST_TIMEOUT", Key: "app.timeout"},
		{Name: "FORGE_TEST_LABEL", Key: "app.nested.label"},
	}
	c := decodeApp(t, load(t, l, opts))
	if c.Name != "123" || c.Password != "true" || !c.Debug || c.Workers != 9 || c.Timeout != "5s" || c.Nested.Label != "" || !reflect.DeepEqual(c.Tags, []string{"a", "b"}) {
		t.Fatal("environment values did not honor schema types")
	}
	for _, raw := range []string{"secret", "", "[1]", "true", "1\ninjected=2"} {
		t.Setenv("FORGE_TEST_WORKERS", raw)
		if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrDecode) {
			t.Fatalf("invalid typed environment value %q: %v", raw, err)
		}
	}
}

func TestEnvironmentBindingsKeepOrdinaryMapKeysCaseSensitive(t *testing.T) {
	t.Setenv("FORGE_TEST_LABEL_UPPER", "upper")
	t.Setenv("FORGE_TEST_LABEL_LOWER", "lower")
	opts := options(t)
	opts.Env = []config.EnvBinding{
		{Name: "FORGE_TEST_LABEL_UPPER", Key: "app.labels.X-Demo"},
		{Name: "FORGE_TEST_LABEL_LOWER", Key: "app.labels.x-demo"},
	}
	c := decodeApp(t, load(t, newLoader(t), opts))
	if want := (map[string]string{"X-Demo": "upper", "x-demo": "lower"}); !reflect.DeepEqual(c.Labels, want) {
		t.Fatalf("ordinary map keys were folded: %#v", c.Labels)
	}
}

func TestInvalidBindings(t *testing.T) {
	t.Setenv("FORGE_BAD_BINDING", "sensitive")
	tests := []struct {
		bindings []config.EnvBinding
		kind     error
	}{
		{[]config.EnvBinding{{Name: "", Key: "app.name"}}, config.ErrSchema},
		{[]config.EnvBinding{{Name: "BAD=NAME", Key: "app.name"}}, config.ErrSchema},
		{[]config.EnvBinding{{Name: "FORGE_BAD_BINDING", Key: "app"}}, config.ErrSchema},
		{[]config.EnvBinding{{Name: "FORGE_BAD_BINDING", Key: "app..name"}}, config.ErrSchema},
		{[]config.EnvBinding{{Name: "A", Key: "app.name"}, {Name: "B", Key: "app.name"}}, config.ErrSchema},
		{[]config.EnvBinding{{Name: "A", Key: "app.name"}, {Name: "A", Key: "app.workers"}}, config.ErrSchema},
		{[]config.EnvBinding{{Name: "FORGE_BAD_BINDING", Key: "unknown.name"}}, config.ErrUnknownField},
		{[]config.EnvBinding{{Name: "FORGE_BAD_BINDING", Key: "app.unknown"}}, config.ErrUnknownField},
		{[]config.EnvBinding{{Name: "FORGE_BAD_BINDING", Key: "app.name.child"}}, config.ErrUnknownField},
		// Even an absent variable must not hide a binding typo.
		{[]config.EnvBinding{{Name: "FORGE_UNSET_TYPO_TEST", Key: "app.naem"}}, config.ErrUnknownField},
	}
	for _, tc := range tests {
		opts := options(t)
		opts.Env = tc.bindings
		if _, err := newLoader(t).Load(context.Background(), opts); !errors.Is(err, tc.kind) || strings.Contains(err.Error(), "sensitive") {
			t.Fatalf("bad binding: %v", err)
		}
	}
}

func TestSnapshotImmutabilityAndDecode(t *testing.T) {
	l, opts := newLoader(t), options(t)
	overrides := map[string]any{"app": map[string]any{
		"tags": []string{"original"}, "items": []any{map[string]any{"name": "original", "token": "token"}},
		"labels": map[string]string{"key": "original"},
	}}
	opts.Overrides = overrides
	writeFile(t, opts.BaseDir, "base/app.toml", "[app]\nname='original'\n")
	s := load(t, l, opts)
	overrides["app"].(map[string]any)["tags"].([]string)[0] = "mutated"
	opts.Defaults["app"].(map[string]any)["name"] = "mutated"
	opts.SensitiveKeys = []string{"app.name"}
	files := s.Files()
	files[0] = "mutated"
	value, ok := s.Value("app")
	if !ok {
		t.Fatal("section missing")
	}
	table := value.(map[string]any)
	table["name"] = "mutated"
	table["tags"].([]any)[0] = "mutated"
	table["items"].([]any)[0].(map[string]any)["name"] = "mutated"
	table["labels"].(map[string]any)["key"] = "mutated"
	c := decodeApp(t, s)
	c.Tags[0], c.Items[0].Name, c.Labels["key"] = "mutated", "mutated", "mutated"
	if got := decodeApp(t, s); got.Name != "original" || got.Tags[0] != "original" || got.Items[0].Name != "original" || got.Labels["key"] != "original" || s.Files()[0] == "mutated" {
		t.Fatal("mutable state escaped snapshot")
	}
	if _, ok := s.Value("absent"); ok {
		t.Fatal("missing path found")
	}
	if _, ok := s.Value("app.name.child"); ok {
		t.Fatal("scalar treated as table")
	}
	if s.Source("absent") != "configuration" {
		t.Fatal("unknown source should be generic")
	}
	for _, dst := range []any{nil, appConfig{}, (*appConfig)(nil), new(string), new(map[string]any)} {
		if err := s.Decode("app", dst); !errors.Is(err, config.ErrSchema) {
			t.Fatalf("invalid decode target: %v", err)
		}
	}
	if err := s.Decode("absent", new(appConfig)); !errors.Is(err, config.ErrSectionNotFound) {
		t.Fatal(err)
	}
	target := struct {
		Name int `toml:"name"`
	}{Name: 42}
	if err := s.Decode("app", &target); err == nil || target.Name != 42 {
		t.Fatal("failed decode partially mutated destination")
	}
}

func TestRedactedDiagnostics(t *testing.T) {
	l, opts := newLoader(t), options(t)
	opts.Overrides = map[string]any{
		"app": map[string]any{
			"name": "visible", "password": "hidden-password", "api_key": "hidden-api-key", "opaque": "hidden-opaque",
			"items": []any{map[string]any{"name": "visible", "token": "hidden-nested-token"}},
			"meta":  map[string]any{"Authorization": "hidden-auth", "Cookie": "hidden-cookie", "private-key": "hidden-key", "client_secret": "hidden-secret", "pwd": "hidden-pwd"},
		},
		"database": map[string]any{"dsn": "hidden-dsn", "password": "hidden-db-password"},
	}
	opts.SensitiveKeys = []string{"app.opaque"}
	s := load(t, l, opts)
	for _, v := range []any{s, *s} {
		for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
			text := fmt.Sprintf(format, v)
			if strings.Contains(text, "hidden-") || !strings.Contains(text, "visible") {
				t.Fatalf("diagnostic leak: %s", text)
			}
		}
		text, err := json.Marshal(v)
		if err != nil || strings.Contains(string(text), "hidden-") {
			t.Fatalf("JSON leak: %s / %v", text, err)
		}
	}
	var output strings.Builder
	slog.New(slog.NewJSONHandler(&output, nil)).Info("config", "snapshot", s)
	if strings.Contains(output.String(), "hidden-") {
		t.Fatal("slog leak")
	}
	redacted := s.Redacted()
	redacted["app"].(map[string]any)["name"] = "mutated"
	if decodeApp(t, s).Name != "visible" {
		t.Fatal("redaction returned live map")
	}
	if got, _ := s.Value("database.dsn"); got != "hidden-dsn" {
		t.Fatal("redaction damaged actual values")
	}
	writeFile(t, opts.BaseDir, "test/app.toml", "[app.meta]\nnon_finite=nan\n")
	if text := load(t, l, opts).String(); strings.Contains(text, "hidden-") || !strings.Contains(text, "unavailable") {
		t.Fatalf("JSON-unsupported value not safe: %s", text)
	}
}

func TestSchemaAndInputErrors(t *testing.T) {
	for _, schemas := range []map[string]any{nil, {}, {"app": nil}, {"app": 1}, {"app": map[string]any{}}, {"../app": appConfig{}}} {
		if _, err := config.NewLoader(schemas); !errors.Is(err, config.ErrSchema) {
			t.Fatalf("bad schema: %v", err)
		}
	}
	if _, err := config.NewLoader(map[string]any{"app": appConfig{}}, nil); !errors.Is(err, config.ErrSchema) {
		t.Fatal(err)
	}
	var zero config.Loader
	if _, err := zero.Load(context.Background(), options(t)); !errors.Is(err, config.ErrSchema) {
		t.Fatal(err)
	}
	for _, inputs := range []map[string]any{
		{"rogue": map[string]any{"name": "hidden"}},
		{"app": "hidden"},
		{"app": map[string]any{"unknown": "hidden"}},
		{"app": map[string]any{"workers": "hidden"}},
		{"app": map[string]any{"name": nil}},
		{"app": map[string]any{"name": func() {}}},
	} {
		opts := options(t)
		opts.Overrides = inputs
		if _, err := newLoader(t).Load(context.Background(), opts); err == nil || strings.Contains(err.Error(), "hidden") {
			t.Fatalf("invalid override not rejected safely: %v", err)
		}
	}
	opts := options(t)
	opts.SensitiveKeys = []string{"app..name"}
	if _, err := newLoader(t).Load(context.Background(), opts); !errors.Is(err, config.ErrSchema) {
		t.Fatal(err)
	}
}

func TestCyclicProgrammaticInputs(t *testing.T) {
	cyclicMap := map[string]any{}
	cyclicMap["self"] = cyclicMap
	cyclicSlice := make([]any, 1)
	cyclicSlice[0] = cyclicSlice
	type node struct {
		Next *node `toml:"next"`
	}
	cyclicStruct := new(node)
	cyclicStruct.Next = cyclicStruct
	for _, value := range []any{cyclicMap, cyclicSlice, cyclicStruct} {
		opts := options(t)
		opts.Overrides = map[string]any{"app": map[string]any{"meta": value}}
		if _, err := newLoader(t).Load(context.Background(), opts); !errors.Is(err, config.ErrSchema) {
			t.Fatalf("cyclic input must fail without a panic: %v", err)
		}
	}
}

func TestSourcesAndCancellation(t *testing.T) {
	l, opts := newLoader(t), options(t)
	for _, path := range []string{"", filepath.Join(opts.BaseDir, "missing")} {
		opts.BaseDir = path
		if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrSource) {
			t.Fatalf("invalid root: %v", err)
		}
	}
	opts = options(t)
	file := writeFile(t, opts.BaseDir, "regular-file", "not a directory")
	opts.BaseDir = file
	if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrSource) {
		t.Fatal(err)
	}
	opts = options(t)
	writeFile(t, opts.BaseDir, "base/app.toml.tmp", "invalid")
	writeFile(t, opts.BaseDir, "base/.app.toml", "invalid")
	writeFile(t, opts.BaseDir, "base/nested/app.toml", "invalid")
	writeFile(t, opts.BaseDir, "base/README.md", "invalid")
	if len(load(t, l, opts).Files()) != 0 {
		t.Fatal("unexpected file or recursion")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Load(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	cancelDuringValidation := newLoader(t, func(context.Context, *config.Snapshot) error { cancel(); return nil })
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	if _, err := cancelDuringValidation.Load(ctx, opts); !errors.Is(err, context.Canceled) {
		t.Fatalf("late cancellation ignored: %v", err)
	}
}

func TestSymlinkIsolation(t *testing.T) {
	l, opts := newLoader(t), options(t)
	dev := writeFile(t, opts.BaseDir, "development/app.toml", "[app]\nname='development'\n")
	opts.Environment = config.Production
	if err := os.Symlink(filepath.Dir(dev), filepath.Join(opts.BaseDir, "production")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrSource) {
		t.Fatal("symlinked environment bypassed isolation")
	}
	if err := os.Remove(filepath.Join(opts.BaseDir, "production")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(opts.BaseDir, "production"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dev, filepath.Join(opts.BaseDir, "production", "app.toml")); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Load(context.Background(), opts); !errors.Is(err, config.ErrSource) {
		t.Fatal("symlinked file bypassed isolation")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(opts.BaseDir, alias); err != nil {
		t.Fatal(err)
	}
	opts.BaseDir, opts.Environment = alias, config.Development
	if _, err := l.Load(t.Context(), opts); !errors.Is(err, config.ErrSource) {
		t.Fatal("symlinked configuration root was accepted")
	}
}

func TestConcurrentLoadsAndSnapshotReads(t *testing.T) {
	l, opts := newLoader(t), options(t)
	initial := load(t, l, opts)
	const n = 20
	versions := make(chan uint64, n)
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			s, err := l.Load(context.Background(), opts)
			if err != nil {
				t.Error(err)
				return
			}
			versions <- s.Version()
			for range 10 {
				var c appConfig
				if err := initial.Decode("app", &c); err != nil {
					t.Error(err)
				}
				initial.Value("app")
				initial.Redacted()
				_ = initial.String()
				initial.Files()
			}
		})
	}
	wg.Wait()
	close(versions)
	seen := map[uint64]bool{}
	for version := range versions {
		if seen[version] || version <= initial.Version() {
			t.Fatal("non-monotonic or duplicate load version")
		}
		seen[version] = true
	}
	if len(seen) != n || initial.Version() != 1 {
		t.Fatal("snapshot changed or loads lost")
	}
}

type namedRetry struct {
	Multiplier *float64 `toml:"multiplier"`
}
type namedService struct {
	Retry namedRetry `toml:"retry"`
}
type namedSection struct {
	Services map[string]namedService `toml:"services"`
}

func TestNamedFilesRejectScalarSchemaField(t *testing.T) {
	type section struct {
		Services string `toml:"services"`
		Label    string `toml:"label"`
	}
	l, err := config.NewLoader(map[string]any{"svc": section{}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = l.Load(t.Context(), config.LoadOptions{
		BaseDir: t.TempDir(), Environment: config.Test,
		NamedFiles: []config.NamedFiles{{Section: "svc", Directory: "services", Map: "services"}},
		Defaults:   map[string]any{"svc": map[string]any{"services": "scalar"}},
		Overrides:  map[string]any{"svc": map[string]any{"label": "example"}},
	})
	detail, ok := errors.AsType[*config.Error](err)
	if !ok || detail.Path != "svc.services" || !errors.Is(err, config.ErrSchema) {
		t.Fatalf("expected named file schema error, got %v", err)
	}
}

func TestNamedSourcesChangedTreatsShadowedNaNAsUnchanged(t *testing.T) {
	l, err := config.NewLoader(map[string]any{"svc": namedSection{}})
	if err != nil {
		t.Fatal(err)
	}
	opts := config.LoadOptions{
		BaseDir: t.TempDir(), Environment: config.Development,
		NamedFiles: []config.NamedFiles{{Section: "svc", Directory: "services", Map: "services"}},
	}
	base := "base/services/api.toml"
	dev := "development/services/api.toml"
	writeFile(t, opts.BaseDir, base, "[retry]\nmultiplier = nan\n")
	writeFile(t, opts.BaseDir, dev, "[retry]\nmultiplier = 2.0\n")
	first := load(t, l, opts)
	// The finite development value shadows the base NaN.
	if v, _ := first.Value("svc.services.api.retry.multiplier"); v != 2.0 {
		t.Fatalf("development value should win, got %v", v)
	}
	second := load(t, l, opts)
	if first.NamedSourcesChanged(second) || second.NamedSourcesChanged(first) {
		t.Fatal("unchanged shadowed NaN reported as a source change")
	}
	writeFile(t, opts.BaseDir, base, "[retry]\nmultiplier = 3.0\n")
	if !first.NamedSourcesChanged(load(t, l, opts)) {
		t.Fatal("NaN replaced by a finite shadowed value was not detected")
	}
	writeFile(t, opts.BaseDir, base, "[retry]\nmultiplier = nan\n")
	writeFile(t, opts.BaseDir, dev, "[retry]\nmultiplier = 4.0\n")
	if !first.NamedSourcesChanged(load(t, l, opts)) {
		t.Fatal("edit to the winning value was not detected")
	}
}
