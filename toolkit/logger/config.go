package logger

import (
	"time"

	"github.com/RongStudy/forgeGo/toolkit/config"
	"github.com/RongStudy/forgeGo/toolkit/logger/internal/rotatewriter"
)

// FileConfig configures a single-process rotating destination.
type FileConfig struct {
	Filename   string `toml:"filename"`
	MaxSizeMB  int    `toml:"max_size_mb"`
	MaxBackups int    `toml:"max_backups"`
	MaxAgeDays int    `toml:"max_age_days"`
	Compress   bool   `toml:"compress"`
	LocalTime  bool   `toml:"local_time"`
}

// Config defines logging output. Start with DefaultConfig for safe defaults.
type Config struct {
	Enabled         bool       `toml:"enabled"`
	MinLevel        string     `toml:"min_level"`
	Format          string     `toml:"format"`
	Output          string     `toml:"output"`
	Caller          bool       `toml:"caller"`
	StacktraceLevel string     `toml:"stacktrace_level"`
	TimeFormat      string     `toml:"time_format"`
	Timezone        string     `toml:"timezone"`
	File            FileConfig `toml:"file"`
}

// DefaultConfig returns enabled JSON/stdout logging in UTC at INFO.
func DefaultConfig() Config {
	return Config{Enabled: true, MinLevel: "info", Format: "json", Output: "stdout", StacktraceLevel: "error", TimeFormat: time.RFC3339Nano, Timezone: "UTC", File: FileConfig{MaxSizeMB: 100, MaxBackups: 10, MaxAgeDays: 7}}
}

// Validate checks output and rotation rules without creating resources.
func (c Config) Validate() error {
	if !c.Enabled {
		return nil
	}
	bad := func(k, r string) error { return &config.FieldError{Field: k, Reason: r} }
	if _, err := ParseLevel(c.MinLevel); err != nil {
		return bad("min_level", "must name a supported level")
	}
	if c.Format != "json" && c.Format != "console" {
		return bad("format", "must be json or console")
	}
	if c.Output != "stdout" && c.Output != "stderr" && c.Output != "file" && c.Output != "both" {
		return bad("output", "must be stdout, stderr, file or both")
	}
	if c.StacktraceLevel != "" && c.StacktraceLevel != "none" {
		if _, err := ParseLevel(c.StacktraceLevel); err != nil {
			return bad("stacktrace_level", "must name a supported level or none")
		}
	}
	if c.Timezone != "" {
		if _, err := time.LoadLocation(c.Timezone); err != nil {
			return bad("timezone", "must be a known timezone")
		}
	}
	if c.Output == "file" || c.Output == "both" {
		if c.File.Filename == "" {
			return bad("file.filename", "is required")
		}
		calendar, err := rotatewriter.ValidateFilename(c.File.Filename)
		if err != nil {
			return bad("file.filename", err.Error())
		}
		if c.File.MaxSizeMB < 0 || c.File.MaxSizeMB > 1024*1024 {
			return bad("file.max_size_mb", "must be between 0 and 1048576")
		}
		if c.File.MaxSizeMB == 0 && !calendar {
			return bad("file.max_size_mb", "must be positive for a fixed filename")
		}
		if c.File.MaxBackups < 0 || c.File.MaxAgeDays < 0 {
			return bad("file", "retention limits must be non-negative")
		}
	}
	return nil
}
