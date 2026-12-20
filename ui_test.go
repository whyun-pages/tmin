package main

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/xuri/excelize/v2"

	"local/excel-synth/internal/synth"
)

// fakeSystem answers dialogs with the paths a test gives.
type fakeSystem struct {
	open, save string
	revealed   []string
}

func (f *fakeSystem) OpenFile(string, fileFilter) (string, error)         { return f.open, nil }
func (f *fakeSystem) SaveFile(string, string, fileFilter) (string, error) { return f.save, nil }
func (f *fakeSystem) Reveal(path string) error {
	f.revealed = append(f.revealed, path)
	return nil
}

// newTester shows the window at the earlier web interface's size, running
// background work at once.
func newTester(t *testing.T) (*Model, *fakeSystem, *ui.Tester) {
	t.Helper()
	sys := &fakeSystem{}
	m := newModel(&App{}, sys)
	m.inline = true
	tt := ui.NewTesterWith(m.view, 1280, 860, ui.TesterOptions{})
	tt.SetLocale("zh-CN")
	t.Cleanup(tt.Close)
	return m, sys, tt
}

// shot saves the window as a PNG where TMIN_PNG says, to look at.
func shot(t *testing.T, tt *ui.Tester, name string) {
	dir := os.Getenv("TMIN_PNG")
	if dir == "" {
		return
	}
	tt.Frame()
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func click(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	if err := tt.Click(label); err != nil {
		t.Fatalf("click %q: %v\ntexts: %q", label, err, tt.Texts())
	}
}

func TestDemoWorkflow(t *testing.T) {
	m, sys, tt := newTester(t)
	shot(t, tt, "1-welcome")
	click(t, tt, "打开虚构演示，查看关联与公式")
	if m.step.Peek() != stepRules || !tt.HasText("订单") || !tt.HasText("客户ID") {
		t.Fatalf("demo not shown: step %d, texts %q", m.step.Peek(), tt.Texts())
	}
	shot(t, tt, "2-rules")

	// The demo's rules are confirmed; the delivery check is still missing.
	click(t, tt, "生成并校验预览")
	if !strings.Contains(m.status.Peek(), "交付确认") {
		t.Fatalf("status %q", m.status.Peek())
	}
	click(t, tt, "我已确认表名、列名、行数、空值位置、保留的列值、枚举及公式常量可交付，并已配置必要的业务关联。")
	click(t, tt, "生成并校验预览")
	if m.step.Peek() != stepPreview || m.result.Peek() == nil {
		t.Fatalf("no preview: step %d, status %q, error %q", m.step.Peek(), m.status.Peek(), m.errorText.Peek())
	}
	shot(t, tt, "3-preview")

	sys.save = filepath.Join(t.TempDir(), "out.xlsx")
	click(t, tt, "导出测试 Excel")
	if _, err := os.Stat(sys.save); err != nil {
		t.Fatalf("not exported: %v; status %q, error %q", err, m.status.Peek(), m.errorText.Peek())
	}
	click(t, tt, "打开所在文件夹")
	if len(sys.revealed) != 1 || sys.revealed[0] != sys.save {
		t.Fatalf("revealed %q", sys.revealed)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside bindings: %v", u)
	}
}

func openDemo(t *testing.T, tt *ui.Tester) {
	t.Helper()
	click(t, tt, "打开虚构演示，查看关联与公式")
}

// An unapplied draft holds the field until it is applied or given up.
func TestDraftGuardsFieldChange(t *testing.T) {
	m, _, tt := newTester(t)
	openDemo(t, tt)
	click(t, tt, "配置 订单")
	// 订单状态 is the last row, below the table's fold: reach it by keyboard.
	click(t, tt, "订单ID")
	for range 7 {
		tt.Key(0, ui.KeyDown)
	}
	tt.Frame()
	if m.key.Peek() != "订单!H" || m.draft.kind.Peek() != "enum" {
		t.Fatalf("key %q kind %q", m.key.Peek(), m.draft.kind.Peek())
	}
	tt.Advance(0)
	shot(t, tt, "4-enum")

	m.draft.values.Set("待付款\n已付款\n已取消\n已退款")
	tt.Frame()
	if !m.dirty.Peek() || !tt.HasText("有未应用的修改。") {
		t.Fatalf("draft not dirty; texts %q", tt.Texts())
	}
	click(t, tt, "数量")
	if m.choice.Peek() == nil || m.key.Peek() != "订单!H" {
		t.Fatalf("switched without asking: key %q", m.key.Peek())
	}
	shot(t, tt, "5-guard")
	click(t, tt, "放弃修改")
	if m.key.Peek() != "订单!C" || m.dirty.Peek() {
		t.Fatalf("key %q dirty %v", m.key.Peek(), m.dirty.Peek())
	}

	// Applying keeps the change, confirmed.
	m.selectField("订单!H")
	tt.Frame()
	m.draft.values.Set("待付款\n已退款")
	tt.Frame()
	click(t, tt, "应用并确认")
	if r := m.ruleFor("订单!H"); len(r.Values) != 2 || !r.Confirmed || m.dirty.Peek() {
		t.Fatalf("rule %+v dirty %v", r, m.dirty.Peek())
	}

	// The kind picker groups the kinds and tells why some do not suit.
	// The table's header says 替换方式 too; click the picker itself.
	r := m.kindEl.Bounds()
	tt.ClickAt(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Frame()
	if !tt.HasText("文本与个人信息") || !tt.HasText("保留并重算原公式（该列没有原公式）") {
		t.Fatalf("kinds %q", tt.Texts())
	}
	shot(t, tt, "6-kinds")
	tt.Key(0, ui.KeyEscape)
	if u := tt.Untracked(); len(u) > 0 {
		t.Errorf("signals read once, outside bindings: %v", u)
	}
}

func TestBatchSetsPickedFields(t *testing.T) {
	m, _, tt := newTester(t)
	openDemo(t, tt)
	click(t, tt, "选择 姓名 用于批量操作")
	click(t, tt, "选择 地址 用于批量操作")
	if !tt.HasText("已选 2 个字段") {
		t.Fatalf("texts %q", tt.Texts())
	}
	shot(t, tt, "7-batch")
	click(t, tt, "设为并确认")
	for _, k := range []string{"客户!B", "客户!D"} {
		if r := m.ruleFor(k); r.Kind != "text" || !r.Confirmed {
			t.Errorf("%s: %+v", k, r)
		}
	}
	if m.picked.PeekLen() != 0 || tt.HasText("已选 2 个字段") {
		t.Error("the picked fields stay picked")
	}
}

// A field the generator rejects is shown with its message.
func TestGenerateErrorFocusesField(t *testing.T) {
	m, _, tt := newTester(t)
	openDemo(t, tt)
	click(t, tt, "导出 客户")
	if m.included("客户") {
		t.Fatal("客户 still exported")
	}
	m.setReviewed(true)
	tt.Frame()
	click(t, tt, "生成并校验预览")
	if m.issue.Peek().Key != "订单!B" || m.key.Peek() != "订单!B" || m.step.Peek() != stepRules {
		t.Fatalf("issue %+v key %q step %d error %q", m.issue.Peek(), m.key.Peek(), m.step.Peek(), m.errorText.Peek())
	}
	if !tt.HasText("✕ 校验失败") {
		t.Fatalf("texts %q", tt.Texts())
	}
	shot(t, tt, "8-field-error")
}

func TestSaveAndImportRules(t *testing.T) {
	m, sys, tt := newTester(t)
	openDemo(t, tt)
	sys.save = filepath.Join(t.TempDir(), "rules")
	tt.Key(ui.Cmd, ui.KeyS)
	if _, err := os.Stat(sys.save + ".json"); err != nil {
		t.Fatalf("not saved: %v, error %q", err, m.errorText.Peek())
	}
	m.setRule(func() (r synth.Rule) { r = m.ruleFor("客户!B"); r.Kind = "blank"; return }())
	tt.Frame()
	sys.open = sys.save + ".json"
	click(t, tt, "导入规则")
	if r := m.ruleFor("客户!B"); r.Kind != "name" || r.Confirmed {
		t.Fatalf("imported %+v", r)
	}
	if !strings.Contains(m.status.Peek(), "已导入") {
		t.Fatalf("status %q", m.status.Peek())
	}
}

// A workbook opens with the header row set, and reads again with another.
func TestOpenAndReloadWorkbook(t *testing.T) {
	m, sys, tt := newTester(t)
	sys.open = writeWorkbook(t)
	click(t, tt, "选择 Excel 文件")
	if m.step.Peek() != stepRules || m.book.Peek().Name != "source.xlsx" {
		t.Fatalf("step %d error %q", m.step.Peek(), m.errorText.Peek())
	}
	if col, _ := m.column("Sheet1!A"); col.Name != "标题" {
		t.Fatalf("header 1: %q", col.Name)
	}
	m.reloadRow.Set(2)
	tt.Frame()
	click(t, tt, "重新读取")
	if col, _ := m.column("Sheet1!A"); col.Name != "编号" || m.book.Peek().HeaderRow != 2 {
		t.Fatalf("header 2: %q, error %q", col.Name, m.errorText.Peek())
	}
	shot(t, tt, "9-opened")

	// Dropping a workbook on the window opens it too.
	m2, _, tt2 := newTester(t)
	if !tt2.DropFiles(ui.Point{X: 600, Y: 400}, sys.open) {
		t.Fatal("the window did not take the dropped file")
	}
	if m2.book.Peek() == nil || m2.book.Peek().Name != "source.xlsx" {
		t.Fatalf("drop did not open: error %q", m2.errorText.Peek())
	}
}


// writeWorkbook makes an .xlsx whose real header is on row 2.
func writeWorkbook(t *testing.T) string {
	t.Helper()
	f := excelize.NewFile()
	defer f.Close()
	rows := [][]any{{"标题"}, {"编号", "名称"}, {1, "甲"}, {2, "乙"}}
	for i, row := range rows {
		cell, _ := excelize.CoordinatesToCellName(1, i+1)
		if err := f.SetSheetRow("Sheet1", cell, &row); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), "source.xlsx")
	if err := f.SaveAs(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFitWindow(t *testing.T) {
	for _, c := range []struct {
		work mygo.Rectangle
		w, h int
	}{
		{mygo.Rectangle{Width: 2560, Height: 1400}, 1280, 860},
		{mygo.Rectangle{Width: 1536, Height: 816}, 1280, 768},
		{mygo.Rectangle{}, 1280, 860},
	} {
		if w, h := fitWindow(c.work); w != c.w || h != c.h {
			t.Errorf("fitWindow(%v) = %dx%d, want %dx%d", c.work, w, h, c.w, c.h)
		}
	}
}

// A bound that does not read as a number holds the rule back.
func TestBadNumberBlocksApply(t *testing.T) {
	m, _, tt := newTester(t)
	openDemo(t, tt)
	click(t, tt, "配置 订单")
	click(t, tt, "数量")
	before := m.ruleFor("订单!C")
	if before.Kind != "number" {
		t.Fatalf("订单!C is %q", before.Kind)
	}
	m.draft.minText.Set("")
	tt.Frame()
	if !m.dirty.Peek() || !tt.HasText("请输入数字") {
		t.Fatalf("dirty %v; texts %q", m.dirty.Peek(), tt.Texts())
	}
	click(t, tt, "应用并确认")
	if m.draft.err.Peek() != "最小值请输入数字。" || m.ruleFor("订单!C").Min != before.Min {
		t.Fatalf("applied: err %q rule %+v", m.draft.err.Peek(), m.ruleFor("订单!C"))
	}
	m.draft.minText.Set("2")
	tt.Frame()
	click(t, tt, "应用并确认")
	if r := m.ruleFor("订单!C"); r.Min != 2 || !r.Confirmed || m.dirty.Peek() {
		t.Fatalf("rule %+v dirty %v err %q", r, m.dirty.Peek(), m.draft.err.Peek())
	}
}
