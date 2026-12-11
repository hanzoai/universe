package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func fakeS3(t *testing.T) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	objs := map[string][]byte{}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			objs[r.URL.Path] = b
			w.WriteHeader(http.StatusOK)
		case http.MethodHead:
			b, ok := objs[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Length", itoa(len(b)))
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			b, ok := objs[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(b)
		case http.MethodDelete:
			delete(objs, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		}
	}))
}

func itoa(n int) string {
	return string(bytes.TrimSpace([]byte(strings.TrimSpace(fmtInt(n)))))
}

func fmtInt(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestArchiveIdempotencyDivergenceAndRestore(t *testing.T) {
	srv := fakeS3(t)
	defer srv.Close()

	dir := t.TempDir()
	seg := "000000010000000000000042"
	src := filepath.Join(dir, seg)
	payload := bytes.Repeat([]byte("HANZO-PG18-WAL-PAGE-"), 4096)
	if err := os.WriteFile(src, payload, 0o600); err != nil {
		t.Fatal(err)
	}

	client := srv.Client()
	// 1. Initial archive succeeds.
	if err := archiveSegment(client, src, seg, srv.URL+"/hanzo-sql-backups", "wal"); err != nil {
		t.Fatalf("initial archive: %v", err)
	}
	// 2. Idempotent re-archive of identical bytes succeeds.
	if err := archiveSegment(client, src, seg, srv.URL+"/hanzo-sql-backups", "wal"); err != nil {
		t.Fatalf("idempotent archive: %v", err)
	}
	// 3. Divergent bytes for same segment name MUST fail loudly!
	alt := filepath.Join(dir, "alt")
	if err := os.WriteFile(alt, []byte("different-timeline"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := archiveSegment(client, alt, seg, srv.URL+"/hanzo-sql-backups", "wal"); err == nil {
		t.Fatal("expected divergent WAL archive to fail, got nil")
	}
	// 4. Restore verifies SHA-256 and reproduces exact bytes.
	dst := filepath.Join(dir, "restored", seg)
	if err := restoreSegment(client, seg, dst, srv.URL+"/hanzo-sql-backups", "wal"); err != nil {
		t.Fatalf("restore: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("restored bytes mismatch (err=%v len=%d want=%d)", err, len(got), len(payload))
	}
}
