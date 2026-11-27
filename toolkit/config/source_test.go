package config

import (
	"errors"
	"os"
	"testing"
)

func TestCheckedDirRequiresSameDirectory(t *testing.T) {
	selected, other := t.TempDir(), t.TempDir()
	info, err := os.Lstat(selected)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := checkedDir(info, func() (*os.Root, error) { return os.OpenRoot(selected) })
	if err != nil {
		t.Fatal(err)
	}
	if err := dir.Close(); err != nil {
		t.Fatal(err)
	}
	if dir, err := checkedDir(info, func() (*os.Root, error) { return os.OpenRoot(other) }); dir != nil || !errors.Is(err, errSourceChanged) {
		t.Fatal("accepted a different directory handle", dir, err)
	}
}
