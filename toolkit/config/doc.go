// Package config loads domain-specific TOML files into validated, immutable
// snapshots. It has no dependency on Forge, file watchers, or background tasks.
//
// Precedence is Defaults < base files < environment files < explicitly bound
// environment variables < Overrides. Tables merge recursively; arrays replace.
// All sections must have registered struct schemas. Strict decoding applies to
// each input layer, so an override cannot conceal an unknown or mistyped field.
//
// Snapshot diagnostics are redacted. Decode and Value deliberately provide real
// configuration values and must not be logged. Validators should return a
// FieldError with a static reason, never a message containing secret values.
package config
