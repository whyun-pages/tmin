package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"local/excel-synth/internal/synth"
)

var typeNames = map[string]string{"text": "文本", "number": "数值", "bool": "布尔", "date": "日期", "formula": "公式", "mixed": "混合", "blank": "空列"}

var kindNames = map[string]string{
	"pending": "请选择规则", "text": "测试文本", "name": "测试姓名", "address": "测试地址", "phone": "测试电话（000 前缀）", "email": "测试邮箱",
	"number": "随机数值", "bool": "随机布尔值", "enum": "指定枚举", "id": "主键（唯一映射）", "foreign": "关联主键", "date": "随机日期",
	"after": "基于日期生成后置日期", "formula": "自定义计算公式", "source_formula": "保留并重算原公式", "typed": "按单元格原类型生成",
	"keep": "原样保留列值", "blank": "全部置空",
}

type kindGroup struct {
	label string
	kinds []string
}

var kindGroups = []kindGroup{
	{"文本与个人信息", []string{"text", "name", "address", "phone", "email"}},
	{"数值与日期", []string{"number", "bool", "enum", "date", "after", "typed"}},
	{"主键与关联", []string{"id", "foreign"}},
	{"公式", []string{"formula", "source_formula"}},
	{"保留与置空", []string{"keep", "blank"}},
}

// batchKinds need no extra parameters, so they can be set on many fields at once.
var batchKinds = []string{"text", "name", "address", "phone", "email", "bool", "typed", "keep", "blank"}

// suggestedKinds may be confirmed in bulk without further input.
var suggestedKinds = []string{"text", "name", "address", "phone", "email", "number", "bool", "typed", "blank"}

// sampledKinds do not depend on other fields; only these get live samples.
var sampledKinds = []string{"text", "name", "address", "phone", "email", "bool", "number", "enum", "date", "typed", "id"}

const (
	stepWorkbook = 1
	stepRules    = 2
	stepPreview  = 3

	tabRules   = 0
	tabPreview = 1
)

// fieldIssue is a field that failed validation while generating.
type fieldIssue struct{ Key, Message string }

type choiceButton struct {
	ID, Label string
	Primary   bool
}

// choice is a question the choice dialog asks. done runs with the button
// chosen, or the last button's ID when the dialog is dismissed.
type choice struct {
	Title, Message string
	Buttons        []choiceButton
	done           func(id string)
	answered       bool
}

// Model is the state of the window: the workbook, its rules, the rule being
// edited and the step of the workflow. Signals hold what the view shows; the
// methods are what app.js did between renders.
type Model struct {
	app *App
	sys system
	// inline runs background work and dialogs at once, for tests.
	inline bool
	ctx    *ui.Context

	book       *ui.Signal[*synth.Book]
	config     *ui.Signal[synth.Config]
	demo       *ui.Signal[bool]
	step       *ui.Signal[int]
	tab        *ui.Signal[int]
	sheet      *ui.Signal[string]
	key        *ui.Signal[string]
	tableKey   *ui.Signal[string]
	result     *ui.Signal[*synth.Result]
	issue      *ui.Signal[fieldIssue]
	picked     *ui.Set[string]
	reviewed   *ui.Signal[bool]
	status     *ui.Signal[string]
	busy       *ui.Signal[string]
	busyShown  *ui.Signal[bool]
	lastExport *ui.Signal[string]
	headerRow  *ui.Signal[float64]
	reloadRow  *ui.Signal[float64]
	errorText  *ui.Signal[string]
	errorOpen  *ui.Signal[bool]
	choice     *ui.Signal[*choice]
	attention  *ui.Signal[bool]
	batchKind  *ui.Signal[string]

	draft *draft
	dirty *ui.Memo[bool]

	savedSnapshot   string
	reviewSignature string
	attentionCancel func()

	tableEl    *ui.TableElement[synth.Column, string]
	kindEl     ui.Element
	reviewedEl ui.Element
	firstOpen  ui.Element
}

func newModel(app *App, sys system) *Model {
	m := &Model{
		app:        app,
		sys:        sys,
		book:       ui.NewSignal[*synth.Book](nil),
		config:     ui.NewSignalFunc(synth.Config{}, nil),
		demo:       ui.NewSignal(false),
		step:       ui.NewSignal(stepWorkbook),
		tab:        ui.NewSignal(tabRules),
		sheet:      ui.NewSignal(""),
		key:        ui.NewSignal(""),
		tableKey:   ui.NewSignal(""),
		result:     ui.NewSignal[*synth.Result](nil),
		issue:      ui.NewSignal(fieldIssue{}),
		picked:     ui.NewSet[string](),
		reviewed:   ui.NewSignal(false),
		status:     ui.NewSignal("选择文件后，只显示字段结构，不展示真实业务值。"),
		busy:       ui.NewSignal(""),
		busyShown:  ui.NewSignal(false),
		lastExport: ui.NewSignal(""),
		headerRow:  ui.NewSignal(1.0),
		reloadRow:  ui.NewSignal(1.0),
		errorText:  ui.NewSignal(""),
		errorOpen:  ui.NewSignal(false),
		choice:     ui.NewSignal[*choice](nil),
		attention:  ui.NewSignal(false),
		batchKind:  ui.NewSignal(batchKinds[0]),
	}
	m.draft = newDraft()
	m.dirty = ui.NewMemo(func() bool {
		col, ok := m.currentColumn()
		if !ok || col.Covered {
			return false
		}
		// A bound that does not read is a change not yet usable.
		if m.draft.numberError() != "" {
			return true
		}
		return ruleJSON(m.draftRule(), false) != ruleJSON(m.ruleFor(col.Key), false)
	})
	return m
}

/* ---------- reading the workbook and its rules ---------- */

func (m *Model) columns() []synth.Column {
	b := m.book.Get()
	if b == nil {
		return nil
	}
	var out []synth.Column
	for _, s := range b.Sheets {
		out = append(out, s.Columns...)
	}
	return out
}

func (m *Model) column(key string) (synth.Column, bool) {
	for _, col := range m.columns() {
		if col.Key == key {
			return col, true
		}
	}
	return synth.Column{}, false
}

func (m *Model) currentColumn() (synth.Column, bool) { return m.column(m.key.Get()) }

func (m *Model) sheetNamed(name string) (synth.Sheet, bool) {
	if b := m.book.Get(); b != nil {
		for _, s := range b.Sheets {
			if s.Name == name {
				return s, true
			}
		}
	}
	return synth.Sheet{}, false
}

func (m *Model) currentSheet() (synth.Sheet, bool) { return m.sheetNamed(m.sheet.Get()) }

func (m *Model) ruleFor(key string) synth.Rule {
	for _, r := range m.config.Get().Rules {
		if r.Key == key {
			return r
		}
	}
	return synth.Rule{Key: key, Kind: "pending"}
}

func (m *Model) rulesByKey() map[string]synth.Rule {
	out := map[string]synth.Rule{}
	for _, r := range m.config.Get().Rules {
		out[r.Key] = r
	}
	return out
}

// setRule replaces a rule in a new copy of the configuration: the last
// result keeps the configuration it was made with.
func (m *Model) setRule(rule synth.Rule) {
	c := m.config.Peek()
	c.Rules = slices.Clone(c.Rules)
	for i := range c.Rules {
		if c.Rules[i].Key == rule.Key {
			c.Rules[i] = rule
		}
	}
	m.config.Set(c)
}

func (m *Model) included(sheet string) bool { return slices.Contains(m.config.Get().Sheets, sheet) }

// cfg is the configuration sent to the generator: the rules with the delivery check.
func (m *Model) cfg() synth.Config {
	c := m.config.Peek()
	c.Reviewed = m.reviewed.Peek()
	return c
}

func columnLabel(col synth.Column) string {
	return fmt.Sprintf("%s / %s [%s]", col.Sheet, col.Name, col.Letter)
}

/* ---------- field states ---------- */

func fieldState(col synth.Column, rule synth.Rule, issue fieldIssue) (label, state string) {
	switch {
	case col.Covered:
		return "— 被合并覆盖", "covered"
	case issue.Key == col.Key:
		return "✕ 校验失败", "error"
	case rule.Kind == "pending" || rule.Kind == "":
		return "○ 待配置", "pending"
	case rule.Confirmed:
		return "✓ 已确认", "ok"
	}
	return "◐ 待确认", "pending"
}

func (m *Model) state(col synth.Column) (string, string) {
	return fieldState(col, m.ruleFor(col.Key), m.issue.Get())
}

func isDone(state string) bool { return state == "ok" || state == "covered" }

// pendingColumns are the columns of exported sheets still to configure or confirm.
func (m *Model) pendingColumns() []synth.Column {
	b := m.book.Get()
	if b == nil {
		return nil
	}
	rules, issue, sheets := m.rulesByKey(), m.issue.Get(), m.config.Get().Sheets
	var out []synth.Column
	for _, s := range b.Sheets {
		if !slices.Contains(sheets, s.Name) {
			continue
		}
		for _, col := range s.Columns {
			r, ok := rules[col.Key]
			if !ok {
				r = synth.Rule{Kind: "pending"}
			}
			if _, st := fieldState(col, r, issue); !isDone(st) {
				out = append(out, col)
			}
		}
	}
	return out
}

func (m *Model) sheetPending(s synth.Sheet) int {
	rules, issue := m.rulesByKey(), m.issue.Get()
	n := 0
	for _, col := range s.Columns {
		if _, st := fieldState(col, rules[col.Key], issue); !isDone(st) {
			n++
		}
	}
	return n
}

// blocker says what keeps the preview from being generated, and what to do about it.
func (m *Model) blocker() (text, action string) {
	switch {
	case len(m.config.Get().Sheets) == 0:
		return "请选择要导出的工作表", ""
	case m.dirty.Get():
		return "当前字段有未应用的修改", "dirty"
	}
	if n := len(m.pendingColumns()); n > 0 {
		return fmt.Sprintf("还剩 %d 处待处理", n), "pending"
	}
	if !m.reviewed.Get() {
		return "字段规则已确认，还需勾选下方的交付确认", "review"
	}
	return "", ""
}

/* ---------- unsaved rules and delivery review ---------- */

// ruleJSON compares rules; the confirmation is ignored unless confirmed is set.
func ruleJSON(r synth.Rule, confirmed bool) string {
	if !confirmed {
		r.Confirmed = false
	}
	if r.Values == nil {
		r.Values = []string{}
	}
	b, _ := json.Marshal(r)
	return string(b)
}

// snapshot is what saved rules hold. Confirmations are not part of them:
// imports always reset them.
func (m *Model) snapshot() string {
	c := m.config.Peek()
	rules := make([]json.RawMessage, len(c.Rules))
	for i, r := range c.Rules {
		rules[i] = json.RawMessage(ruleJSON(r, false))
	}
	b, _ := json.Marshal(struct {
		Sheets         []string
		PreserveBlanks bool
		KeepFormulas   bool
		Rules          []json.RawMessage
	}{c.Sheets, c.PreserveBlanks, c.KeepFormulas, rules})
	return string(b)
}

func (m *Model) hasUnsavedRules() bool {
	return m.book.Peek() != nil && !m.demo.Peek() && (m.dirty.Peek() || m.snapshot() != m.savedSnapshot)
}

// reviewScope is everything the delivery check attests to: exported sheets,
// blank positions, original values and typed constants.
func (m *Model) reviewScope() string {
	c := m.config.Peek()
	var originals []string
	var constants []any
	for _, r := range c.Rules {
		switch r.Kind {
		case "keep", "source_formula":
			originals = append(originals, r.Key+":"+r.Kind)
		case "enum":
			constants = append(constants, []any{r.Key, r.ValueType, r.Values})
		case "formula":
			constants = append(constants, []any{r.Key, r.Expression})
		case "text", "id":
			constants = append(constants, []any{r.Key, r.Prefix})
		}
	}
	sheets := slices.Clone(c.Sheets)
	slices.Sort(sheets)
	slices.Sort(originals)
	b, _ := json.Marshal([]any{sheets, c.PreserveBlanks, c.KeepFormulas, originals, constants})
	return string(b)
}

func (m *Model) setReviewed(v bool) {
	m.reviewed.Set(v)
	m.reviewSignature = ""
	if v {
		m.reviewSignature = m.reviewScope()
	}
}

func (m *Model) checkReviewScope() string {
	if !m.reviewed.Peek() || m.reviewScope() == m.reviewSignature {
		return ""
	}
	m.setReviewed(false)
	return " 交付内容有变化，请重新勾选交付确认。"
}

/* ---------- dialogs and background work ---------- */

func (m *Model) setStatus(text string) { m.status.Set(text) }

func (m *Model) showError(err any) {
	text := fmt.Sprint(err)
	if e, ok := err.(error); ok {
		text = e.Error()
	}
	m.errorText.Set(text)
	m.errorOpen.Set(true)
}

func (m *Model) choose(title, message string, buttons []choiceButton, done func(id string)) {
	if done == nil {
		done = func(string) {}
	}
	m.choice.Set(&choice{Title: title, Message: message, Buttons: buttons, done: done})
}

// answer closes the choice dialog with the button id.
func (m *Model) answer(ch *choice, id string) {
	if ch.answered {
		return
	}
	ch.answered = true
	if m.choice.Peek() == ch {
		m.choice.Set(nil)
	}
	ch.done(id)
}

// post runs fn on the main thread.
func (m *Model) post(fn func()) {
	if m.inline || m.ctx == nil {
		fn()
		return
	}
	m.ctx.Post(fn)
}

// spawn runs fn off the main thread.
func (m *Model) spawn(fn func()) {
	if m.inline {
		fn()
		return
	}
	go fn()
}

// background runs work off the main thread while the window takes no
// input, showing label for work that takes a while, then done with its value.
func background[T any](m *Model, label string, work func() (T, error), done func(T)) {
	if m.busy.Peek() != "" {
		return
	}
	m.busy.Set(label)
	m.busyShown.Set(false)
	cancel := func() {}
	if m.ctx != nil && !m.inline {
		// Block input at once, but show the card only for slow work, to avoid flashing.
		cancel = m.ctx.After(300*time.Millisecond, func() {
			if m.busy.Peek() == label {
				m.busyShown.Set(true)
			}
		})
	}
	m.spawn(func() {
		v, err := work()
		m.post(func() {
			cancel()
			m.busy.Set("")
			m.busyShown.Set(false)
			if err != nil {
				m.showError(err)
				return
			}
			done(v)
		})
	})
}

// pick asks the system for a path off the main thread, then runs then with it.
func (m *Model) pick(ask func() (string, error), then func(path string)) {
	m.spawn(func() {
		path, err := ask()
		m.post(func() {
			if err != nil {
				m.showError(err)
			} else if path != "" {
				then(path)
			}
		})
	})
}

/* ---------- guards ---------- */

// guardDirty runs then once the field being edited has no unapplied changes.
func (m *Model) guardDirty(then func()) {
	if !m.dirty.Peek() {
		then()
		return
	}
	col, _ := m.column(m.key.Peek())
	m.choose("当前字段有未应用的修改", fmt.Sprintf("「%s」的修改尚未应用。", columnLabel(col)), []choiceButton{
		{ID: "apply", Label: "应用并确认", Primary: true},
		{ID: "discard", Label: "放弃修改"},
		{ID: "stay", Label: "留在此处"},
	}, func(id string) {
		switch id {
		case "apply":
			if m.applyRule(true) {
				then()
			}
		case "discard":
			m.resetDraft()
			then()
		default:
			if m.kindEl.Valid() {
				m.kindEl.Focus()
			}
		}
	})
}

// confirmLeaveWorkbook runs then once unsaved rules are saved or given up.
func (m *Model) confirmLeaveWorkbook(action string, then func()) {
	if !m.hasUnsavedRules() {
		then()
		return
	}
	note := ""
	if m.dirty.Peek() {
		note = "当前字段还有未应用的修改，保存时不包含这部分。"
	}
	m.choose("当前规则尚未保存", fmt.Sprintf("「%s」的字段规则有未保存的修改。%s后，这些规则将被替换。%s", m.book.Peek().Name, action, note), []choiceButton{
		{ID: "save", Label: "保存规则后继续", Primary: true},
		{ID: "discard", Label: "不保存，继续"},
		{ID: "cancel", Label: "取消"},
	}, func(id string) {
		switch id {
		case "save":
			m.saveConfig(then)
		case "discard":
			then()
		}
	})
}

/* ---------- steps and sessions ---------- */

func (m *Model) setStep(step int) {
	m.step.Set(step)
	switch step {
	case stepRules:
		m.tab.Set(tabRules)
	case stepPreview:
		m.tab.Set(tabPreview)
	}
}

func (m *Model) invalidate() {
	m.result.Set(nil)
	m.lastExport.Set("")
	m.setStep(stepRules)
}

func (m *Model) refreshRules(message string) {
	m.invalidate()
	m.setStatus(message + m.checkReviewScope())
}

type previousSession struct {
	book    *synth.Book
	config  synth.Config
	unsaved bool
}

// loadSession shows a workbook read anew. Re-reading with another header
// row (previous) keeps the rules the user changed, unconfirmed; untouched
// suggestions are replaced by the new suggestions for the new header.
// It returns how many changed rules were kept.
func (m *Model) loadSession(s *Session, previous *previousSession) int {
	if s == nil {
		return 0
	}
	c := s.Config
	if c.Sheets == nil {
		c.Sheets = []string{}
	}
	c.Rules = slices.Clone(c.Rules)
	carried := 0
	if previous != nil {
		suggested := map[string]string{}
		for _, sh := range previous.book.Sheets {
			for _, col := range sh.Columns {
				suggested[col.Key] = ruleJSON(col.Rule, false)
			}
		}
		old := map[string]synth.Rule{}
		for _, r := range previous.config.Rules {
			old[r.Key] = r
		}
		usable := map[string]bool{}
		names := map[string]bool{}
		for _, sh := range s.Book.Sheets {
			names[sh.Name] = true
			for _, col := range sh.Columns {
				usable[col.Key] = !col.Covered
			}
		}
		for i, r := range c.Rules {
			kept, ok := old[r.Key]
			if !ok || kept.Kind == "pending" || !usable[r.Key] || ruleJSON(kept, false) == suggested[r.Key] {
				continue
			}
			kept.Confirmed = false
			c.Rules[i] = kept
			carried++
		}
		c.Sheets = []string{}
		for _, name := range previous.config.Sheets {
			if names[name] {
				c.Sheets = append(c.Sheets, name)
			}
		}
		c.PreserveBlanks, c.KeepFormulas = previous.config.PreserveBlanks, previous.config.KeepFormulas
	}
	m.book.Set(s.Book)
	m.demo.Set(s.Demo)
	m.config.Set(c)
	m.result.Set(nil)
	m.issue.Set(fieldIssue{})
	m.lastExport.Set("")
	m.picked.Clear()
	m.savedSnapshot = m.snapshot()
	if previous != nil && previous.unsaved {
		m.savedSnapshot = ""
	}
	sheet := s.Book.Sheets[0]
	if len(c.Sheets) > 0 {
		sheet, _ = m.sheetNamed(c.Sheets[0])
	}
	m.sheet.Set(sheet.Name)
	m.key.Set(firstKey(sheet))
	m.headerRow.Set(float64(s.Book.HeaderRow))
	m.reloadRow.Set(float64(s.Book.HeaderRow))
	m.setReviewed(false)
	m.resetDraft()
	m.setStep(stepRules)
	return carried
}

func firstKey(s synth.Sheet) string {
	if len(s.Columns) == 0 {
		return ""
	}
	return s.Columns[0].Key
}

/* ---------- workbook actions ---------- */

var (
	xlsxFilter = fileFilter{Name: "Excel 工作簿", Extensions: []string{"xlsx"}}
	jsonFilter = fileFilter{Name: "规则配置", Extensions: []string{"json"}}
)

func (m *Model) openWorkbook(row int) {
	m.confirmLeaveWorkbook("打开新的工作簿", func() {
		m.pick(func() (string, error) { return m.sys.OpenFile("选择 Excel 数据表", xlsxFilter) }, func(path string) {
			m.openPath(path, row)
		})
	})
}

// openPath reads the workbook at path without asking about unsaved rules.
func (m *Model) openPath(path string, row int) {
	background(m, "正在读取工作簿", func() (*Session, error) { return m.app.OpenWorkbookFile(path, row) }, func(s *Session) {
		m.loadSession(s, nil)
		m.setStatus(fmt.Sprintf("已读取 %d 张工作表。仅展示结构；请逐列检查关联、枚举和业务约束。", len(s.Book.Sheets)))
	})
}

// dropFiles opens the first workbook dropped on the window.
func (m *Model) dropFiles(files []string) {
	for _, path := range files {
		if strings.EqualFold(pathExt(path), ".xlsx") {
			row := int(m.headerRow.Peek())
			if m.step.Peek() > stepWorkbook {
				row = int(m.reloadRow.Peek())
			}
			m.guardDirty(func() {
				m.confirmLeaveWorkbook("打开新的工作簿", func() { m.openPath(path, row) })
			})
			return
		}
	}
	m.showError("请拖入 .xlsx 工作簿。")
}

func (m *Model) openDemo() {
	m.confirmLeaveWorkbook("打开虚构演示", func() {
		background(m, "正在打开虚构演示", m.app.LoadDemo, func(s *Session) {
			m.loadSession(s, nil)
			m.setStatus("已打开虚构演示。可以直接生成预览，查看关联与公式。")
		})
	})
}

func (m *Model) reloadHeader() {
	row := int(m.reloadRow.Peek())
	b := m.book.Peek()
	if b == nil {
		return
	}
	if row == b.HeaderRow {
		m.setStatus(fmt.Sprintf("当前已使用第 %d 行作为表头。", row))
		return
	}
	m.guardDirty(func() {
		previous := &previousSession{book: b, config: m.config.Peek(), unsaved: m.hasUnsavedRules()}
		background(m, "正在重新读取工作簿", func() (*Session, error) { return m.app.ReloadWorkbook(row) }, func(s *Session) {
			carried := m.loadSession(s, previous)
			kept := ""
			if carried > 0 {
				kept = fmt.Sprintf("，沿用 %d 条你修改过的字段规则", carried)
			}
			m.setStatus(fmt.Sprintf("已按第 %d 行表头重新读取%s。字段可能已变化，请重新确认。", row, kept))
		})
	})
}

func (m *Model) previousStep() {
	m.setStep(m.step.Peek() - 1)
	if m.step.Peek() == stepWorkbook {
		m.setStatus(fmt.Sprintf("当前工作簿「%s」及其规则已保留。", m.book.Peek().Name))
	} else {
		m.setStatus("已返回字段规则。规则未修改时可继续查看当前预览。")
	}
}

func (m *Model) resumeWorkbook() {
	m.setStep(stepRules)
	m.setStatus(fmt.Sprintf("继续配置「%s」。", m.book.Peek().Name))
}

/* ---------- sheets and fields ---------- */

func (m *Model) showSheet(name string) {
	if name == m.sheet.Peek() {
		return
	}
	m.guardDirty(func() {
		s, _ := m.sheetNamed(name)
		m.sheet.Set(name)
		m.key.Set(firstKey(s))
	})
}

func (m *Model) setSheetIncluded(name string, on bool) {
	m.guardDirty(func() {
		c := m.config.Peek()
		sheets := slices.DeleteFunc(slices.Clone(c.Sheets), func(s string) bool { return s == name })
		if on {
			sheets = append(sheets, name)
		}
		c.Sheets = sheets
		m.config.Set(c)
		m.issue.Set(fieldIssue{})
		m.refreshRules("导出范围已更新。")
	})
}

func (m *Model) setOption(set func(c *synth.Config, v bool), v bool) {
	m.guardDirty(func() {
		c := m.config.Peek()
		set(&c, v)
		m.config.Set(c)
		m.issue.Set(fieldIssue{})
		m.refreshRules("交付选项已更新。")
	})
}

// selectField makes key the field being edited, once its draft is applied or given up.
func (m *Model) selectField(key string) {
	if key == m.key.Peek() {
		return
	}
	m.guardDirty(func() { m.key.Set(key) })
}

// focusField shows col in the field table and the editor.
func (m *Model) focusField(col synth.Column) {
	m.sheet.Set(col.Sheet)
	m.key.Set(col.Key)
	m.tab.Set(tabRules)
	m.tableKey.Set(col.Key)
	if m.tableEl != nil && m.tableEl.Valid() {
		ui.Flush()
		if sh, ok := m.sheetNamed(col.Sheet); ok {
			for i, c := range sh.Columns {
				if c.Key == col.Key {
					m.tableEl.Rows.ScrollTo(i, s.Center)
				}
			}
		}
		m.tableEl.Focus()
	}
}

func (m *Model) gotoNextPending() {
	m.guardDirty(func() {
		pending := map[string]bool{}
		for _, col := range m.pendingColumns() {
			pending[col.Key] = true
		}
		ordered := m.columns()
		at := slices.IndexFunc(ordered, func(c synth.Column) bool { return c.Key == m.key.Peek() })
		for _, col := range append(slices.Clone(ordered[at+1:]), ordered[:at+1]...) {
			if pending[col.Key] {
				m.focusField(col)
				return
			}
		}
		m.setStatus("没有待处理的字段。")
	})
}

func (m *Model) confirmSuggested(sheets []string, scope string) {
	m.guardDirty(func() {
		issue := m.issue.Peek()
		c := m.config.Peek()
		c.Rules = slices.Clone(c.Rules)
		covered := map[string]bool{}
		inScope := map[string]bool{}
		for _, col := range m.columns() {
			covered[col.Key] = col.Covered
			inScope[col.Key] = slices.Contains(sheets, col.Sheet)
		}
		count := 0
		for i, r := range c.Rules {
			if covered[r.Key] || !inScope[r.Key] || r.Confirmed || issue.Key == r.Key || !slices.Contains(suggestedKinds, r.Kind) {
				continue
			}
			c.Rules[i].Confirmed = true
			count++
		}
		if count == 0 {
			m.setStatus(scope + "没有可批量确认的普通字段建议。")
			return
		}
		m.config.Set(c)
		m.refreshRules(fmt.Sprintf("已确认%s %d 个普通字段建议。", scope, count))
	})
}

// batchUpdate sets the rules of the picked fields, keeping those that fail
// picked. The checks run off the UI thread, on a copy of the configuration
// that takes each rule as it passes, as one change: a wide workbook with
// thousands of fields picked keeps the window responsive.
func (m *Model) batchUpdate(makeRule func(synth.Rule) synth.Rule, done func(n int) string) {
	m.guardDirty(func() {
		var cols []synth.Column
		for _, col := range m.columns() {
			if !col.Covered && m.picked.PeekHas(col.Key) {
				cols = append(cols, col)
			}
		}
		c := m.config.Peek()
		c.Rules = slices.Clone(c.Rules)
		type outcome struct {
			config   synth.Config
			applied  []string
			failures []string
		}
		background(m, "正在检查所选字段…", func() (outcome, error) {
			at := make(map[string]int, len(c.Rules))
			for i, r := range c.Rules {
				at[r.Key] = i
			}
			var out outcome
			for _, col := range cols {
				i, ok := at[col.Key]
				if !ok {
					continue
				}
				rule := makeRule(c.Rules[i])
				message := ""
				if rule.Kind == "pending" {
					message = columnLabel(col) + "：请先选择替换方式"
				} else {
					message = m.app.ValidateRule(c, rule)
				}
				if message != "" {
					out.failures = append(out.failures, message)
					continue
				}
				c.Rules[i] = rule
				out.applied = append(out.applied, col.Key)
			}
			out.config = c
			return out, nil
		}, func(out outcome) {
			if len(out.applied) > 0 {
				m.config.Set(out.config)
			}
			for _, k := range out.applied {
				m.picked.Delete(k)
				if m.issue.Peek().Key == k {
					m.issue.Set(fieldIssue{})
				}
			}
			extra := ""
			if len(out.failures) > 0 {
				extra = fmt.Sprintf(" %d 个字段未通过检查，仍保持选中。", len(out.failures))
			}
			m.refreshRules(done(len(out.applied)) + extra)
			if len(out.failures) > 0 {
				m.showError(strings.Join(out.failures, "\n"))
			}
		})
	})
}

func (m *Model) batchApply() {
	kind := m.batchKind.Peek()
	m.batchUpdate(func(r synth.Rule) synth.Rule { r.Kind, r.Confirmed = kind, true; return r },
		func(n int) string { return fmt.Sprintf("已将 %d 个字段设为“%s”并确认。", n, kindNames[kind]) })
}

func (m *Model) batchConfirm() {
	m.batchUpdate(func(r synth.Rule) synth.Rule { r.Confirmed = true; return r },
		func(n int) string { return fmt.Sprintf("已确认 %d 个字段。", n) })
}

// pickAll picks, or unpicks, every configurable field of the current sheet.
func (m *Model) pickAll(on bool) {
	s, _ := m.currentSheet()
	for _, col := range s.Columns {
		if !col.Covered {
			m.picked.Set(col.Key, on)
		}
	}
}

/* ---------- applying a rule ---------- */

// applyRule validates the draft and stores it, confirmed or not.
func (m *Model) applyRule(confirmed bool) bool {
	col, ok := m.column(m.key.Peek())
	if !ok || col.Covered {
		return false
	}
	if msg := m.draft.numberError(); msg != "" {
		m.draft.err.Set(msg)
		return false
	}
	rule := m.draftRule()
	if rule.Kind == "id" && strings.TrimSpace(rule.Prefix) == "" {
		rule.Prefix = "TEST"
	}
	rule.Confirmed = confirmed
	if message := m.app.ValidateRule(m.config.Peek(), rule); message != "" {
		m.draft.err.Set(message)
		return false
	}
	m.setRule(rule)
	if m.issue.Peek().Key == rule.Key {
		m.issue.Set(fieldIssue{})
	}
	if confirmed {
		m.refreshRules("字段规则已确认。")
	} else {
		m.refreshRules("字段规则已应用，等待确认。")
	}
	return true
}

// applyAndContinue applies the draft confirmed and moves the focus on.
func (m *Model) applyAndContinue() {
	if !m.applyRule(true) {
		return
	}
	if len(m.pendingColumns()) > 0 {
		m.gotoNextPending()
	} else if m.reviewedEl.Valid() {
		m.reviewedEl.Focus()
	}
}

/* ---------- preview and export ---------- */

func (m *Model) explainBlocker(text, action string) {
	m.setStatus(text + "。")
	switch action {
	case "pending":
		m.gotoNextPending()
	case "review":
		if m.attentionCancel != nil {
			m.attentionCancel()
		}
		m.attention.Set(true)
		if m.ctx != nil {
			m.attentionCancel = m.ctx.After(2400*time.Millisecond, func() { m.attention.Set(false) })
		}
		if m.reviewedEl.Valid() {
			m.reviewedEl.Focus(ui.FocusOptions{FocusVisible: true})
		}
	case "dirty":
		m.guardDirty(func() {})
	}
}

func (m *Model) generate() {
	if m.result.Peek() != nil && !m.dirty.Peek() {
		m.setStep(stepPreview)
		m.setStatus("已打开当前预览。")
		return
	}
	if text, action := m.blocker(); text != "" {
		m.explainBlocker(text, action)
		return
	}
	c := m.cfg()
	background(m, "正在生成并校验测试数据", func() (*PreviewResponse, error) { return m.app.GeneratePreview(c) }, func(r *PreviewResponse) {
		if r.FieldKey != "" {
			col, ok := m.column(r.FieldKey)
			if !ok {
				m.showError(r.Message)
				return
			}
			m.issue.Set(fieldIssue{Key: col.Key, Message: r.Message})
			m.focusField(col)
			m.setStatus("校验失败，请检查所选字段。")
			return
		}
		m.issue.Set(fieldIssue{})
		m.result.Set(r.Result)
		if !slices.ContainsFunc(r.Result.Preview, func(p synth.PreviewSheet) bool { return p.Name == m.sheet.Peek() }) {
			s, _ := m.sheetNamed(r.Result.Preview[0].Name)
			m.sheet.Set(s.Name)
			m.key.Set(firstKey(s))
		}
		m.setStep(stepPreview)
		m.setStatus("校验完成。请查看各工作表的生成预览，再导出 Excel。")
	})
}

// originalColumns are the columns of sheets keeping their original values.
func (m *Model) originalColumns(sheets []string) []synth.Column {
	var out []synth.Column
	for _, col := range m.columns() {
		if slices.Contains(sheets, col.Sheet) && !col.Covered && m.ruleFor(col.Key).Kind == "keep" {
			out = append(out, col)
		}
	}
	return out
}

func previewNames(r *synth.Result) []string {
	var out []string
	for _, p := range r.Preview {
		out = append(out, p.Name)
	}
	return out
}

func (m *Model) export() {
	c := m.cfg()
	if err := m.app.CanExport(c); err != nil {
		m.showError(err)
		return
	}
	m.pick(func() (string, error) { return m.sys.SaveFile("保存测试数据工作簿", "测试数据.xlsx", xlsxFilter) }, func(path string) {
		background(m, "正在保存测试数据", func() (string, error) { return m.app.ExportTo(c, path) }, func(path string) {
			m.lastExport.Set(path)
			r := m.result.Peek()
			rows := 0
			for _, p := range r.Preview {
				rows += p.TotalRows
			}
			kept := ""
			if n := len(m.originalColumns(previewNames(r))); n > 0 {
				kept = fmt.Sprintf("，%d 列原样保留原值", n)
			}
			m.setStatus(fmt.Sprintf("已保存：%s。共 %d 张表、%d 行数据，%d 个关联、%d 个公式%s。", path, r.Sheets, rows, r.RelationCount, r.FormulaCount, kept))
		})
	})
}

func (m *Model) revealExport() {
	path, err := m.app.LastExport()
	if err == nil {
		err = m.sys.Reveal(path)
	}
	if err != nil {
		m.showError(err)
	}
}

/* ---------- saving and importing rules ---------- */

// saveConfig saves the rules, then runs then once they are saved.
func (m *Model) saveConfig(then func()) {
	c := m.cfg()
	m.pick(func() (string, error) { return m.sys.SaveFile("保存字段规则", "替明规则.json", jsonFilter) }, func(path string) {
		background(m, "正在保存字段规则", func() (string, error) { return m.app.SaveConfigTo(c, path) }, func(path string) {
			m.savedSnapshot = m.snapshot()
			m.setStatus(fmt.Sprintf("规则已保存：%s。配置包含表名、列位置和你填写的常量，不含原数据映射。", path))
			if then != nil {
				then()
			}
		})
	})
}

func (m *Model) saveRules() {
	if m.step.Peek() == stepWorkbook || m.busy.Peek() != "" {
		return
	}
	m.guardDirty(func() { m.saveConfig(nil) })
}

func (m *Model) loadRules() {
	m.guardDirty(func() {
		m.confirmLeaveWorkbook("导入规则", func() {
			m.pick(func() (string, error) { return m.sys.OpenFile("导入字段规则", jsonFilter) }, func(path string) {
				background(m, "正在导入字段规则", func() (*ImportResponse, error) { return m.app.LoadConfigFrom(path) }, m.importRules)
			})
		})
	})
}

func (m *Model) importRules(r *ImportResponse) {
	imported := map[string]synth.Rule{}
	for _, rule := range r.Config.Rules {
		imported[rule.Key] = rule
	}
	c := r.Config
	if c.Sheets == nil {
		c.Sheets = []string{}
	}
	c.Rules = nil
	for _, col := range m.columns() {
		rule, ok := imported[col.Key]
		if !ok {
			rule = col.Rule
		}
		rule.Confirmed = false
		c.Rules = append(c.Rules, rule)
	}
	m.config.Set(c)
	m.issue.Set(fieldIssue{})
	m.picked.Clear()
	m.setReviewed(false)
	m.savedSnapshot = m.snapshot()
	m.refreshRules(fmt.Sprintf("已导入 %d 条规则。请重新确认字段设置和业务约束后再生成。", len(imported)))
	if len(r.Unmatched) > 0 {
		m.choose("部分规则未导入", fmt.Sprintf("以下 %d 项在当前工作簿中找不到，已跳过：\n%s", len(r.Unmatched), strings.Join(r.Unmatched, "\n")),
			[]choiceButton{{ID: "ok", Label: "知道了", Primary: true}}, nil)
	}
}
