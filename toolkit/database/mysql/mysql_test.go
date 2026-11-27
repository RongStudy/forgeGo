package mysql

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/database"
)

func TestConnectTimeoutDoesNotBoundQueries(t *testing.T) {
	for _, tc := range []struct {
		name, params                  string
		wantDial, wantRead, wantWrite time.Duration
	}{
		{"default", "", 3 * time.Second, 0, 0},
		{"explicit dial", "?timeout=9s", 9 * time.Second, 0, 0},
		{"explicit io", "?readTimeout=30s&writeTimeout=40s", 3 * time.Second, 30 * time.Second, 40 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := database.DefaultConfig()
			cfg.Enabled, cfg.DSN, cfg.ConnectTimeout = true, "user:pw@tcp(127.0.0.1:3306)/test"+tc.params, "3s"
			parsed, err := connectionConfig(cfg)
			if err != nil {
				t.Fatal(err)
			}
			if parsed.Timeout != tc.wantDial || parsed.ReadTimeout != tc.wantRead || parsed.WriteTimeout != tc.wantWrite {
				t.Fatalf("timeouts dial=%v read=%v write=%v", parsed.Timeout, parsed.ReadTimeout, parsed.WriteTimeout)
			}
		})
	}
}

func TestMySQLDSNValidation(t *testing.T) {
	cfg := database.DefaultConfig()
	cfg.DSN = "secret-malformed-dsn"
	if err := ValidateDSN(cfg); err != nil {
		t.Fatal("disabled database validated DSN", err)
	}
	if _, err := OpenPool(t.Context(), cfg); !errors.Is(err, database.ErrDisabled) {
		t.Fatal(err)
	}
	cfg.Enabled = true
	for _, dsn := range []string{"", "secret-malformed-dsn"} {
		cfg.DSN = dsn
		err := ValidateDSN(cfg)
		var field *config.FieldError
		if !errors.As(err, &field) || field.Field != "dsn" || strings.Contains(err.Error(), "secret") {
			t.Fatalf("want a safe DSN validation error, got %v", err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := OpenPool(ctx, cfg); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
