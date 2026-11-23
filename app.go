package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"local/excel-synth/internal/synth"
)

type App struct {
	mu         sync.Mutex
	book       *synth.Book
	sourcePath string
	result     *synth.Result
}
type Session struct {
	Book   *synth.Book  `json:"book"`
	Config synth.Config `json:"config"`
}

func (a *App) OpenWorkbook(headerRow int) (*Session, error) {
	path, e := application.Get().Dialog.OpenFile().SetTitle("选择 Excel 数据表").AddFilter("Excel 工作簿", "*.xlsx").PromptForSingleSelection()
	if e != nil {
		return nil, errors.New("未能打开文件选择窗口")
	}
	if path == "" {
		return nil, nil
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
	a.result = nil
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
	a.result = nil
	return &Session{Book: b, Config: c}, nil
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

func (a *App) Export(c synth.Config) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.result == nil {
		return "", errors.New("请先生成并检查预览")
	}
	current, _ := json.Marshal(c)
	previous, _ := json.Marshal(a.result.Config)
	if string(current) != string(previous) {
		return "", errors.New("规则已发生变化，请重新生成预览")
	}
	path, e := application.Get().Dialog.SaveFile().SetMessage("保存测试数据工作簿").SetFilename("测试数据.xlsx").AddFilter("Excel 工作簿", "*.xlsx").PromptForSingleSelection()
	if e != nil {
		return "", errors.New("未能打开保存窗口")
	}
	if path == "" {
		return "", nil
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
	if e = atomicWrite(path, a.result.Bytes); e != nil {
		return "", fmt.Errorf("保存失败，请检查目标文件是否已被 Excel 占用：%w", e)
	}
	return path, nil
}

func (a *App) SaveConfig(c synth.Config) (string, error) {
	data, e := synth.ConfigJSON(c)
	if e != nil {
		return "", e
	}
	path, e := application.Get().Dialog.SaveFile().SetMessage("保存字段规则").SetFilename("替明规则.json").AddFilter("规则配置", "*.json").PromptForSingleSelection()
	if e != nil {
		return "", e
	}
	if path == "" {
		return "", nil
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

func (a *App) LoadConfig() (*synth.Config, error) {
	path, e := application.Get().Dialog.OpenFile().SetTitle("导入字段规则").AddFilter("规则配置", "*.json").PromptForSingleSelection()
	if e != nil {
		return nil, e
	}
	if path == "" {
		return nil, nil
	}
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
	keys := map[string]bool{}
	for _, s := range a.book.Sheets {
		for _, col := range s.Columns {
			keys[col.Key] = true
		}
	}
	for _, r := range c.Rules {
		if !keys[r.Key] {
			return nil, fmt.Errorf("当前工作簿找不到规则对应的字段 %q，请检查工作表名和列位置", r.Key)
		}
	}
	a.result = nil
	return &c, nil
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
