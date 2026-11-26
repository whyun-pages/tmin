package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"
	"local/excel-synth/internal/synth"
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

func TestMatchConfigSkipsUnknownFieldsAndSheets(t *testing.T) {
	b, c, err := synth.Demo()
	if err != nil {
		t.Fatal(err)
	}
	total := len(c.Rules)
	c.Rules = append(c.Rules, synth.Rule{Key: "旧表!A", Kind: "text"})
	c.Sheets = append(c.Sheets, "旧表")
	r, err := matchConfig(b, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Config.Rules) != total || len(r.Config.Sheets) != 2 || strings.Join(r.Unmatched, ",") != "字段 旧表!A,工作表 旧表" {
		t.Fatalf("unexpected match result: %d rules, sheets %v, unmatched %v", len(r.Config.Rules), r.Config.Sheets, r.Unmatched)
	}
	if _, err = matchConfig(b, synth.Config{Version: 1, Rules: []synth.Rule{{Key: "旧表!A"}}}); err == nil {
		t.Fatal("config without matching fields accepted")
	}
}

func TestReloadWorkbookUsesCachedSource(t *testing.T) {
	a := &App{}
	if _, err := a.ReloadWorkbook(1); err == nil {
		t.Fatal("reload without a source file accepted")
	}
	f := excelize.NewFile()
	defer f.Close()
	for axis, value := range map[string]any{"A1": "标题", "A2": "编号", "B2": "名称", "A3": 1, "B3": "演示"} {
		if err := f.SetCellValue("Sheet1", axis, value); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	a.sourceData, a.sourcePath = buf.Bytes(), filepath.Join(t.TempDir(), "source.xlsx")
	s, err := a.ReloadWorkbook(2)
	if err != nil {
		t.Fatal(err)
	}
	cols := s.Book.Sheets[0].Columns
	if s.Book.HeaderRow != 2 || s.Book.Sheets[0].Rows != 1 || cols[0].Name != "编号" || cols[1].Name != "名称" || s.Demo {
		t.Fatalf("unexpected reload result: %+v", s.Book)
	}
	if _, err := a.ReloadWorkbook(0); err == nil {
		t.Fatal("header row 0 accepted")
	}
}
