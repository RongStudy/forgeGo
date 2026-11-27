package rotatewriter

import (
	"compress/gzip"
	"errors"
	"io"
	"os"
	"path/filepath"
)

func (w *Writer) compressBackups() error {
	files, err := w.backups()
	if err != nil {
		return err
	}
	var errs []error
	for _, file := range files {
		if !file.compressed {
			if err := compress(file.path); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

func compress(source string) error {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(source), filepath.Base(source)+".gzip-*")
	if err != nil {
		return errors.Join(err, in.Close())
	}
	name := out.Name()
	defer func() { _ = os.Remove(name) }()
	gz := gzip.NewWriter(out)
	_, copyErr := io.Copy(gz, in)
	// Close the reading handle before removing the source (required on
	// Windows, where os.Open does not share delete access).
	inputErr := in.Close()
	gzErr := gz.Close()
	syncErr := out.Sync()
	closeErr := out.Close()
	if err := errors.Join(copyErr, inputErr, gzErr, syncErr, closeErr); err != nil {
		return err
	}
	if _, err := os.Lstat(source + ".gz"); err == nil {
		return errors.New("compressed log backup already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.Rename(name, source+".gz"); err != nil {
		return err
	}
	return os.Remove(source)
}
