package site

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestSaveLoad(t *testing.T) {
	dir := t.TempDir()
	if _, err := Load(dir); err != ErrNotSetUp {
		t.Fatalf("Load before setup = %v", err)
	}
	s := New(dir)
	admin, password, err := NewAdmin()
	if err != nil {
		t.Fatal(err)
	}
	s.Admin, s.Hosting.Mode, s.Hosting.Domain = admin, HTTPS, "play.example.com"
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	got, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Hosting.Domain != "play.example.com" || !strings.HasPrefix(got.Admin.Path, "admin-") || len(got.Admin.Path) != 30 {
		t.Fatalf("loaded = %+v", got)
	}
	if bcrypt.CompareHashAndPassword([]byte(got.Admin.PasswordHash), []byte(password)) != nil {
		t.Fatal("password hash doesn't match")
	}
}

func TestRotatingFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.log")
	r, err := OpenLog(path, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	r.MaxBytes = 100 // tiny limit for the test
	for i := 0; i < 20; i++ {
		fmt.Fprintf(r, "line %02d is about thirty bytes\n", i)
	}
	r.Close()
	for _, p := range []string{path, path + ".1", path + ".2"} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatalf("missing %s", p)
		}
		if info.Size() > 100 {
			t.Errorf("%s is %d bytes, over the limit", p, info.Size())
		}
	}
	if _, err := os.Stat(path + ".3"); err == nil {
		t.Error("kept more old files than asked")
	}
}
