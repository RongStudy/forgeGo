package httpclient

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadFileReplaceUnsupportedOnWindows(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "replacement")
	}))
	defer server.Close()
	client := clientFor(t, tlsConfigFor(server))
	dir := t.TempDir()
	destination := filepath.Join(dir, "download.txt")
	if err := os.WriteFile(destination, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	request, err := client.NewRequest(t.Context(), http.MethodGet, "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.DownloadFile(request, destination, DownloadOptions{Replace: true}); !errors.Is(err, ErrAtomicPublishUnsupported) {
		t.Fatalf("replace error = %v, want ErrAtomicPublishUnsupported", err)
	}
	data, err := os.ReadFile(destination)
	if err != nil || string(data) != "original" {
		t.Fatalf("destination = %q, err = %v", data, err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatalf("destination directory = %v, err = %v", entries, err)
	}
	if err := os.Remove(destination); err != nil {
		t.Fatalf("remove destination after download: %v", err)
	}
}
