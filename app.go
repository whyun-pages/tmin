package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"local/excel-synth/internal/synth"
)

// App holds the open workbook and the last generated result. The view calls
// it from the main thread and from background goroutines, so it locks.
type App struct {
	mu         sync.Mutex
	book       *synth.Book
	sourcePath string
	sourceData []byte
	result     *synth.Result
	lastExport string
}

type Session struct {
	Book   *synth.Book  `json:"book"`
	Config synth.Config `json:"config"`
	Demo   bool         `json:"demo"`
}

// OpenWorkbookFile reads the workbook at path, using headerRow as the header.
func (a *App) OpenWorkbookFile(path string, headerRow int) (*Session, error) {
	if !strings.EqualFold(filepath.Ext(path), ".xlsx") {
		return nil, errors.New("首版仅支持 .xlsx，请先将旧版或宏工作簿另存为 .xlsx")
	}
	stat, e := os.Stat(path)
	if e != nil {
		return nil, errors.New("无法读取选中的文件")
	}
	if stat.Size() > synth.MaxFileSize {
		return nil, errors.New("文件超过 32 MB，请拆分后处理")
	}
	data, e := os.ReadFile(path)
	if e != nil {
		return nil, errors.New("无法读取选中的文件")
	}
	b, e := synth.Inspect(data, filepath.Base(path), headerRow)
	if e != nil {
		return nil, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.book = b
	a.sourcePath = path
	a.sourceData = data
	a.result = nil
	a.lastExport = ""
	return &Session{Book: b, Config: b.DefaultConfig()}, nil
}

// ReloadWorkbook parses the open file again with another header row, without a file dialog.
func (a *App) ReloadWorkbook(headerRow int) (*Session, error) {
	if headerRow < 1 || headerRow > 100 {
		return nil, errors.New("表头行必须为 1 到 100 的整数")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sourceData == nil {
		return nil, errors.New("虚构演示的表头固定为第 1 行，请先选择 Excel 文件")
	}
	b, e := synth.Inspect(a.sourceData, filepath.Base(a.sourcePath), headerRow)
	if e != nil {
		return nil, e
	}
	a.book = b
	a.result = nil
	a.lastExport = ""
	return &Session{Book: b, Config: b.DefaultConfig()}, nil
}

func (a *App) LoadDemo() (*Session, error) {
	b, c, e := synth.Demo()
	if e != nil {
		return nil, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.book = b
	a.sourcePath = ""
	a.sourceData = nil
	a.result = nil
	a.lastExport = ""
	return &Session{Book: b, Config: c, Demo: true}, nil
}

func (a *App) Generate(c synth.Config) (*synth.Result, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.book == nil {
		return nil, errors.New("请先选择 Excel 或打开演示")
	}
	a.result = nil
	r, e := synth.Generate(a.book, c)
	if e != nil {
		return nil, e
	}
	a.result = r
	return r, nil
}

// ValidateRule returns a message for invalid field parameters.
func (a *App) ValidateRule(c synth.Config, draft synth.Rule) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.book == nil {
		return "请先选择 Excel 或打开演示"
	}
	if err := synth.ValidateRule(a.book, c, draft); err != nil {
		return err.Error()
	}
	return ""
}

type SampleResponse struct {
	Samples []string `json:"samples"`
	Message string   `json:"message,omitempty"`
}

// SampleRule returns example values for a draft rule, or its validation message.
func (a *App) SampleRule(c synth.Config, draft synth.Rule) SampleResponse {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.book == nil {
		return SampleResponse{Samples: []string{}, Message: "请先选择 Excel 或打开演示"}
	}
	samples, err := synth.SampleRule(a.book, c, draft)
	if err != nil {
		return SampleResponse{Samples: []string{}, Message: err.Error()}
	}
	return SampleResponse{Samples: samples}
}

type PreviewResponse struct {
	Result   *synth.Result `json:"result,omitempty"`
	FieldKey string        `json:"fieldKey,omitempty"`
	Message  string        `json:"message,omitempty"`
}

// GeneratePreview exposes actionable field errors to the editor.
func (a *App) GeneratePreview(c synth.Config) (*PreviewResponse, error) {
	result, err := a.Generate(c)
	var fieldError *synth.FieldError
	if errors.As(err, &fieldError) {
		return &PreviewResponse{FieldKey: fieldError.Key, Message: fieldError.Error()}, nil
	}
	if err != nil {
		return nil, err
	}
	return &PreviewResponse{Result: result}, nil
}

// CanExport reports why the previewed result cannot be exported with c, before
// the save dialog opens.
func (a *App) CanExport(c synth.Config) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.canExport(c)
}

func (a *App) canExport(c synth.Config) error {
	if a.result == nil {
		return errors.New("请先生成并检查预览")
	}
	current, _ := json.Marshal(c)
	previous, _ := json.Marshal(a.result.Config)
	if string(current) != string(previous) {
		return errors.New("规则已发生变化，请重新生成预览")
	}
	return nil
}

// ExportTo writes the previewed workbook to path and returns the path written.
func (a *App) ExportTo(c synth.Config, path string) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if e := a.canExport(c); e != nil {
		return "", e
	}
	if filepath.Ext(path) == "" {
		path += ".xlsx"
	}
	if !strings.EqualFold(filepath.Ext(path), ".xlsx") {
		return "", errors.New("请使用 .xlsx 扩展名")
	}
	if sameFile(path, a.sourcePath) {
		return "", errors.New("不能覆盖原始工作簿，请选择新的文件名")
	}
	if e := atomicWrite(path, a.result.Bytes); e != nil {
		return "", fmt.Errorf("保存失败，请检查目标文件是否已被 Excel 占用：%w", e)
	}
	a.lastExport = path
	return path, nil
}

// LastExport returns the most recently exported workbook, if it still exists.
func (a *App) LastExport() (string, error) {
	a.mu.Lock()
	path := a.lastExport
	a.mu.Unlock()
	if path == "" {
		return "", errors.New("尚未导出文件")
	}
	if _, e := os.Stat(path); e != nil {
		return "", errors.New("导出的文件已被移动或删除")
	}
	return path, nil
}

// SaveConfigTo writes the rules to path and returns the path written.
func (a *App) SaveConfigTo(c synth.Config, path string) (string, error) {
	data, e := synth.ConfigJSON(c)
	if e != nil {
		return "", e
	}
	if filepath.Ext(path) == "" {
		path += ".json"
	}
	if !strings.EqualFold(filepath.Ext(path), ".json") {
		return "", errors.New("规则文件必须使用 .json 扩展名")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if sameFile(path, a.sourcePath) {
		return "", errors.New("不能覆盖原始文件")
	}
	if e = atomicWrite(path, data); e != nil {
		return "", e
	}
	return path, nil
}

type ImportResponse struct {
	Config    synth.Config `json:"config"`
	Unmatched []string     `json:"unmatched"`
}

// LoadConfigFrom reads rules from path and keeps those that match the open workbook.
func (a *App) LoadConfigFrom(path string) (*ImportResponse, error) {
	f, e := os.Open(path)
	if e != nil {
		return nil, errors.New("无法读取配置文件")
	}
	defer f.Close()
	c, e := synth.ReadConfig(f)
	if e != nil {
		return nil, e
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.book == nil {
		return nil, errors.New("请先打开工作簿")
	}
	response, e := matchConfig(a.book, c)
	if e != nil {
		return nil, e
	}
	a.result = nil
	return response, nil
}

// matchConfig keeps the rules and sheets found in the workbook and lists the rest.
func matchConfig(b *synth.Book, c synth.Config) (*ImportResponse, error) {
	keys := map[string]bool{}
	sheets := map[string]bool{}
	for _, s := range b.Sheets {
		sheets[s.Name] = true
		for _, col := range s.Columns {
			keys[col.Key] = !col.Covered
		}
	}
	rules := []synth.Rule{}
	unmatched := []string{}
	for _, r := range c.Rules {
		if keys[r.Key] {
			rules = append(rules, r)
		} else {
			unmatched = append(unmatched, "字段 "+r.Key)
		}
	}
	if len(rules) == 0 && len(c.Rules) > 0 {
		return nil, errors.New("规则文件中没有与当前工作簿匹配的字段，请检查工作表名和列位置")
	}
	selected := []string{}
	for _, name := range c.Sheets {
		if sheets[name] {
			selected = append(selected, name)
		} else {
			unmatched = append(unmatched, "工作表 "+name)
		}
	}
	c.Rules = rules
	c.Sheets = selected
	return &ImportResponse{Config: c, Unmatched: unmatched}, nil
}

func sameFile(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	aa, _ := filepath.Abs(a)
	bb, _ := filepath.Abs(b)
	if strings.EqualFold(filepath.Clean(aa), filepath.Clean(bb)) {
		return true
	}
	x, e1 := os.Stat(a)
	y, e2 := os.Stat(b)
	return e1 == nil && e2 == nil && os.SameFile(x, y)
}

func atomicWrite(path string, data []byte) error {
	f, e := os.CreateTemp(filepath.Dir(path), ".tmin-*.tmp")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, e = f.Write(data); e != nil {
		f.Close()
		return e
	}
	if e = f.Sync(); e != nil {
		f.Close()
		return e
	}
	if e = f.Close(); e != nil {
		return e
	}
	return os.Rename(tmp, path)
}
