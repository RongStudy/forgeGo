//go:build !unix

package httpclient

// os.Rename does not promise an atomic replacement on non-Unix platforms.
func replaceDownload(string, string) error { return ErrAtomicPublishUnsupported }
