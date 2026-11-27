//go:build unix

package httpclient

import "os"

func replaceDownload(src, dst string) error { return os.Rename(src, dst) }
