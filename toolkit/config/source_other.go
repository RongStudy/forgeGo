//go:build !unix

package config

import "os"

// The caller compares Lstat with the opened handle before reading. Root keeps
// the open within the selected directory on platforms that support confinement.
func openSource(root *os.Root, name string) (*os.File, error) { return root.Open(name) }
