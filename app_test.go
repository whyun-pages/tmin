package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAtomicWriteAndSourceProtection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "source.xlsx")
	if e := atomicWrite(path, []byte("first")); e != nil {
		t.Fatal(e)
	}
	if !sameFile(path, filepath.Join(dir, ".", "source.xlsx")) {
		t.Fatal("same source path not recognized")
	}
	if sameFile(path, filepath.Join(dir, "another.xlsx")) {
		t.Fatal("different output rejected")
	}
	if e := atomicWrite(path, []byte("second")); e != nil {
		t.Fatal(e)
	}
	data, _ := os.ReadFile(path)
	if string(data) != "second" {
		t.Fatal("atomic replacement failed")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatal("temporary files were left behind")
	}
}
