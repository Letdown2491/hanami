package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	khatrublossom "github.com/fiatjaf/khatru/blossom"

	"hanami/internal/blobstore"
	"hanami/internal/blossom"
	"hanami/internal/folders"
	"hanami/internal/privatelist"
	"hanami/internal/privblob"
	"hanami/internal/session"
)

func TestIsTextPreviewable(t *testing.T) {
	yes := [][2]string{{"text/plain", "a.txt"}, {"application/json", "x"}, {"application/octet-stream", "main.go"}, {"", "notes.md"}}
	no := [][2]string{{"image/png", "a.png"}, {"application/octet-stream", "blob.bin"}, {"video/mp4", "v.mp4"}}
	for _, c := range yes {
		if !isTextPreviewable(c[0], c[1]) {
			t.Errorf("isTextPreviewable(%q,%q) = false, want true", c[0], c[1])
		}
	}
	for _, c := range no {
		if isTextPreviewable(c[0], c[1]) {
			t.Errorf("isTextPreviewable(%q,%q) = true, want false", c[0], c[1])
		}
	}
}

// TextView renders a stored blob into a themed, CSP-locked document, escaping
// content (raw path) and rendering Markdown when the file's name says .md.
func TextViewHelper(t *testing.T, name, content string) string {
	t.Helper()
	sessions := session.NewManager(func(ctx context.Context, pk string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	pk := signerSession(t, sessions)

	sha := storeText(t, store, pk, content)
	d.WithHydrator(func(context.Context, []string, string, privatelist.DecryptFunc, []byte) ([]folders.Folder, privatelist.PrivateList) {
		return []folders.Folder{{
			Path: "docs", Name: "Docs", SHAs: []string{sha},
			Files: []folders.FolderFile{{SHA: sha, Name: name}},
		}}, privatelist.PrivateList{}
	})

	rec := httptest.NewRecorder()
	d.TextView(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/textview?sha="+sha, nil)))
	if rec.Code != http.StatusOK {
		t.Fatalf("TextView status = %d", rec.Code)
	}
	if csp := rec.Header().Get("content-security-policy"); !strings.Contains(csp, "default-src 'none'") {
		t.Errorf("missing locked-down CSP, got %q", csp)
	}
	return rec.Body.String()
}

func TestTextViewRawEscapes(t *testing.T) {
	body := TextViewHelper(t, "notes.txt", "<script>bad</script>\nhello")
	if strings.Contains(body, "<script>bad") {
		t.Errorf("raw text should be escaped, got\n%s", body)
	}
	if !strings.Contains(body, "&lt;script&gt;") || !strings.Contains(body, `<pre class="txt">`) {
		t.Errorf("expected an escaped <pre> block, got\n%s", body)
	}
}

func TestTextViewMarkdownRenders(t *testing.T) {
	body := TextViewHelper(t, "readme.md", "# Heading\n\nsome **bold** text")
	if !strings.Contains(body, "<h1>Heading</h1>") || !strings.Contains(body, "<strong>bold</strong>") {
		t.Errorf("markdown should render, got\n%s", body)
	}
	if !strings.Contains(body, `class="md-body"`) {
		t.Errorf("expected the md-body wrapper, got\n%s", body)
	}
}

// A private (encrypted) text file is decrypted in-place and rendered, the
// ciphertext never reaches the output.
func TestTextViewPrivateDecrypts(t *testing.T) {
	sessions := session.NewManager(func(context.Context, string) ([]string, []string) { return nil, nil })
	d, store := testDash(t, sessions)
	pk := signerSession(t, sessions)

	plaintext := "# Secret\n\nhidden **note**"
	keyB64, ivB64, ciphertext, err := privblob.Encrypt([]byte(plaintext))
	if err != nil {
		t.Fatal(err)
	}
	sha := blossom.SHA256Hex(ciphertext)
	if err := store.StoreBlob(context.Background(), sha, "", ciphertext); err != nil {
		t.Fatal(err)
	}
	if err := store.Keep(context.Background(), khatrublossom.BlobDescriptor{SHA256: sha, Size: len(ciphertext), Type: "application/octet-stream"}, pk); err != nil {
		t.Fatal(err)
	}

	size := int64(len(plaintext))
	d.WithHydrator(func(context.Context, []string, string, privatelist.DecryptFunc, []byte) ([]folders.Folder, privatelist.PrivateList) {
		return nil, privatelist.PrivateList{Entries: []privatelist.PrivateEntry{{
			SHA256: sha, Name: "secret.md", Type: "text/plain", Size: &size,
			Encryption: &privatelist.Encryption{Algorithm: "AES-GCM", Key: keyB64, IV: ivB64},
		}}}
	})

	rec := httptest.NewRecorder()
	d.TextView(rec, authReq(d, httptest.NewRequest(http.MethodGet, "/textview?sha="+sha, nil)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "<h1>Secret</h1>") || !strings.Contains(body, "<strong>note</strong>") {
		t.Errorf("private markdown should decrypt and render, got\n%s", body)
	}
}

// storeText writes a blob into the built-in store and returns its sha.
func storeText(t *testing.T, store *blobstore.Store, pk, content string) string {
	t.Helper()
	sha := blossom.SHA256Hex([]byte(content))
	if err := store.StoreBlob(context.Background(), sha, "", []byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := store.Keep(context.Background(), khatrublossom.BlobDescriptor{SHA256: sha, Size: len(content), Type: "text/plain"}, pk); err != nil {
		t.Fatal(err)
	}
	return sha
}
