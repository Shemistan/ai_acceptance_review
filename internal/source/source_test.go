package source

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Shemistan/taskcheck/internal/config"
)

func TestLocalInput(t *testing.T) {
	r := Reader{Stdin: strings.NewReader("задача")}
	if _, err := r.Load(t.Context(), "T1", "-", "target"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(t.Context(), "T2", "-", "target"); err == nil {
		t.Fatal("reused stdin")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "task.txt")
	for _, data := range [][]byte{nil, {0xff}, bytes.Repeat([]byte("a"), config.MaxBytes+1)} {
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Load(t.Context(), "T1", file, "target"); err == nil {
			t.Fatal("bad input accepted")
		}
	}
	if err := os.WriteFile(file, []byte("task"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Load(t.Context(), "T1", link, "target"); err == nil {
		t.Fatal("followed symlink")
	}
}
