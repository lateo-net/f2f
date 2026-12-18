package files

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSensitiveFileKeepsOrdinaryWords checks the boundary used for credential-like names.
// A plural s matches. A longer word, or a letter glued in front, does not.
func TestSensitiveFileKeepsOrdinaryWords(t *testing.T) {
	sensitive := []string{
		"secrets", "credentials", "tokens", "my-secrets.txt", "api/tokens.json",
		"password", "passwords", "passwd", "My Secrets", "API_TOKENS.bak", "token2",
	}
	for _, name := range sensitive {
		if !SensitiveFile(name, "") {
			t.Errorf("expected sensitive: %s", name)
		}
	}
	ordinary := []string{"secretary", "tokenizer", "documentary", "htpasswd", "readme.txt", "mysecrets"}
	for _, name := range ordinary {
		if SensitiveFile(name, "") {
			t.Errorf("expected visible: %s", name)
		}
	}
	if !SensitiveFile("notes.txt", filepath.Join("/home", "fred", "secrets", "notes.txt")) {
		t.Fatal("a clean name under a sensitive directory should be refused")
	}
	if SensitiveFile("notes.txt", filepath.Join("/home", "fred", "notes.txt")) {
		t.Fatal("an ordinary path should stay")
	}
}

// TestIndexDirSkipsSensitiveNames checks that a sensitive file is not hashed
// and that a sensitive directory, including the share root, hides its children.
func TestIndexDirSkipsSensitiveNames(t *testing.T) {
	dir := t.TempDir()
	write := func(path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "readme.txt"), "a")
	write(filepath.Join(dir, "secretary.txt"), "b")
	write(filepath.Join(dir, "tokenizer.txt"), "c")
	write(filepath.Join(dir, "htpasswd.txt"), "d")
	write(filepath.Join(dir, "tokens.txt"), "e")
	write(filepath.Join(dir, "My Secrets", "note.txt"), "f")
	write(filepath.Join(dir, "api", "credentials.json"), "g")

	metas, skipped, err := IndexDirSkipped(dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if skipped != 3 {
		t.Fatalf("skipped = %d, want 3", skipped)
	}
	got := map[string]bool{}
	for _, m := range metas {
		got[m.Name] = true
		if SensitiveMeta(m.Name, m) {
			t.Fatalf("indexed sensitive file %s", m.Name)
		}
	}
	for _, name := range []string{"readme.txt", "secretary.txt", "tokenizer.txt", "htpasswd.txt"} {
		if !got[name] {
			t.Fatalf("missing %s in %+v", name, got)
		}
	}
	for _, name := range []string{"tokens.txt", filepath.Join("My Secrets", "note.txt"), filepath.Join("api", "credentials.json")} {
		if got[name] {
			t.Fatalf("indexed %s", name)
		}
	}

	root := filepath.Join(t.TempDir(), "tokens")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(root, "plain.txt"), "h")
	metas, skipped, err = IndexDirSkipped(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(metas) != 0 || skipped != 1 {
		t.Fatalf("share root named tokens indexed %+v skipped %d", metas, skipped)
	}
}
