package main

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"local/excel-synth/internal/synth"
)

// draft is the rule being edited, before it is applied.
type draft struct {
	kind, prefix, reference, valueType, values, expression *ui.Signal[string]
	min, max, decimals                                     *ui.Signal[float64]
	// minText and maxText are the bounds of a random number as typed: the
	// rule takes them only once they read as numbers.
	minText, maxText *ui.Signal[string]
	numericID                                              *ui.Signal[bool]
	start, end                                             *ui.Signal[time.Time]
	// err is the last validation message of the draft.
	err *ui.Signal[string]

	samples      *ui.Signal[samples]
	sampleSeq    int
	sampleCancel func()
}

// samples are the example values of the draft, or why there are none.
type samples struct {
	text   string
	values []string
	failed bool
}

func newDraft() *draft {
	return &draft{
		kind: ui.NewSignal("pending"), prefix: ui.NewSignal(""), reference: ui.NewSignal(""),
		valueType: ui.NewSignal("text"), values: ui.NewSignal(""), expression: ui.NewSignal(""),
		min: ui.NewSignal(0.0), max: ui.NewSignal(0.0), decimals: ui.NewSignal(0.0),
		minText: ui.NewSignal(""), maxText: ui.NewSignal(""),
		numericID: ui.NewSignal(false),
		start:     ui.NewSignal(time.Time{}), end: ui.NewSignal(time.Time{}),
		err:     ui.NewSignal(""),
		samples: ui.NewSignalFunc(samples{}, nil),
	}
}

func parseDate(v string) time.Time {
	t, err := time.ParseInLocation("2006-01-02", v, time.Local)
	if err != nil {
		return time.Time{}
	}
	return t
}

func formatDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006-01-02")
}

func splitLines(v string) []string {
	out := []string{}
	for _, line := range strings.Split(v, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			out = append(out, line)
		}
	}
	return out
}

// resetDraft starts the draft again from the rule of the current field.
func (m *Model) resetDraft() {
	d := m.draft
	r := ui.Untrack(func() synth.Rule { return m.ruleFor(m.key.Get()) })
	d.kind.Set(r.Kind)
	d.prefix.Set(r.Prefix)
	d.reference.Set(r.Reference)
	d.valueType.Set(cmpOr(r.ValueType, "text"))
	d.values.Set(strings.Join(r.Values, "\n"))
	d.expression.Set(r.Expression)
	d.min.Set(r.Min)
	d.max.Set(r.Max)
	d.minText.Set(formatNumber(r.Min))
	d.maxText.Set(formatNumber(r.Max))
	d.decimals.Set(float64(r.Decimals))
	d.numericID.Set(r.NumericID)
	d.start.Set(parseDate(r.Start))
	d.end.Set(parseDate(r.End))
	d.err.Set("")
}

func cmpOr(v, fallback string) string {
	if v == "" {
		return fallback
	}
	return v
}

// draftRule is the stored rule of the current field with what the draft
// changes for its kind: fields the kind does not use keep their values.
func (m *Model) draftRule() synth.Rule {
	d := m.draft
	r := m.ruleFor(m.key.Get())
	r.Kind = d.kind.Get()
	r.Confirmed = false
	switch r.Kind {
	case "text":
		r.Prefix = d.prefix.Get()
	case "number":
		if v, err := parseNumber(d.minText.Get()); err == nil {
			r.Min = v
		}
		if v, err := parseNumber(d.maxText.Get()); err == nil {
			r.Max = v
		}
		r.Decimals = int(d.decimals.Get())
	case "id":
		r.Prefix, r.NumericID = d.prefix.Get(), d.numericID.Get()
	case "foreign":
		r.Reference = d.reference.Get()
	case "enum":
		// An empty type is text: showing it as text changes nothing.
		if vt := d.valueType.Get(); vt != "text" || r.ValueType != "" {
			r.ValueType = vt
		}
		r.Values = splitLines(d.values.Get())
	case "date":
		r.Start, r.End = formatDate(d.start.Get()), formatDate(d.end.Get())
	case "after":
		r.Reference = d.reference.Get()
		r.Min, r.Max = d.min.Get(), d.max.Get()
	case "formula":
		r.Expression = strings.TrimSpace(d.expression.Get())
	}
	return r
}

// scheduleSamples asks for examples of the draft once it rests a moment.
func (m *Model) scheduleSamples() {
	d := m.draft
	if d.sampleCancel != nil {
		d.sampleCancel()
		d.sampleCancel = nil
	}
	d.sampleSeq++
	seq := d.sampleSeq
	col, ok := m.column(m.key.Peek())
	if !ok || col.Covered {
		d.samples.Set(samples{})
		return
	}
	if msg := m.draft.numberError(); msg != "" {
		d.samples.Set(samples{text: msg, failed: true})
		return
	}
	rule := m.draftRule()
	switch {
	case rule.Kind == "pending":
		d.samples.Set(samples{})
		return
	case rule.Kind == "keep":
		d.samples.Set(samples{text: "原样保留，此处不展示原值。"})
		return
	case rule.Kind == "blank":
		d.samples.Set(samples{text: "示例：全部为空"})
		return
	case !slices.Contains(sampledKinds, rule.Kind):
		d.samples.Set(samples{text: "该方式依赖其他字段，生成预览后可查看结果。"})
		return
	}
	d.samples.Set(samples{text: "正在生成示例…"})
	c := m.config.Peek()
	run := func() {
		m.spawn(func() {
			r := m.app.SampleRule(c, rule)
			m.post(func() {
				if seq != d.sampleSeq {
					return
				}
				switch {
				case r.Message != "":
					d.samples.Set(samples{text: r.Message, failed: true})
				case len(r.Samples) == 0:
					d.samples.Set(samples{text: "该列没有可生成示例的非空单元格。"})
				default:
					d.samples.Set(samples{values: r.Samples})
				}
			})
		})
	}
	if m.inline || m.ctx == nil {
		run()
		return
	}
	d.sampleCancel = m.ctx.After(350*time.Millisecond, run)
}

// referenceColumns are the other configurable columns of exported sheets that pass ok.
func (m *Model) referenceColumns(col synth.Column, ok func(synth.Column) bool) []synth.Column {
	sheets := m.config.Get().Sheets
	var out []synth.Column
	for _, c := range m.columns() {
		if !c.Covered && c.Key != col.Key && slices.Contains(sheets, c.Sheet) && ok(c) {
			out = append(out, c)
		}
	}
	return out
}

// peekColumn finds a column without following the workbook, as a view's body reads.
func (m *Model) peekColumn(key string) (synth.Column, bool) {
	var ok bool
	col := ui.Untrack(func() synth.Column {
		c, found := m.column(key)
		ok = found
		return c
	})
	return col, ok
}

func (m *Model) isPrimaryKey(c synth.Column) bool { return m.ruleFor(c.Key).Kind == "id" }

func (m *Model) isBaseDate(col synth.Column) func(synth.Column) bool {
	return func(c synth.Column) bool {
		k := m.ruleFor(c.Key).Kind
		return c.Sheet == col.Sheet && (k == "date" || k == "after")
	}
}

// kindAvailability says why a kind cannot (disabled) or cannot yet (a note only) be used for col.
func (m *Model) kindAvailability(kind string, col synth.Column) (disabled bool, note string) {
	switch {
	case col.FormulaCount > 0 && (kind == "keep" || kind == "id" || kind == "foreign"):
		return true, "列中含公式"
	case kind == "source_formula" && col.FormulaCount == 0:
		return true, "该列没有原公式"
	case kind == "foreign" && len(m.referenceColumns(col, m.isPrimaryKey)) == 0:
		return false, "需先设置主键"
	case kind == "after" && len(m.referenceColumns(col, m.isBaseDate(col))) == 0:
		return false, "需先设置日期字段"
	}
	return false, ""
}

/* ---------- the editor panel ---------- */

var (
	editorPanel   = s.Of(s.Width(296), s.NoShrink(true), s.Padding(24, 20), s.Gap(0), s.Background(colEditor), s.BorderWidth(0, 0, 0, 1), s.BorderColor(colLine))
	editorHeading = s.Of(s.FontSize(11), s.TextColor(colMuted), s.Margin(0, 0, 20, 0))
	fieldLabel    = s.Of(s.FontSize(12), s.FontWeight(s.Medium), s.Margin(16, 0, 7, 0))
	sampleChip    = s.Of(mono, s.FontSize(11), s.Background(s.Hex("#eef3f5")), s.Radius(3), s.Padding(1, 6), s.TextColor(colInk))
	formulaBox    = s.Of(mono, s.FontSize(11), s.Background(s.Hex("#eef3f5")), s.Radius(4), s.Padding(10), s.Margin(12, 0, 0, 0))
)

type editorKey struct {
	book *synth.Book
	key  string
}

func (m *Model) editorPanel() {
	ui.ScrollView().Style(editorPanel).Children(func() {
		ui.Row().Style(editorHeading).Children(func() {
			ui.Text("字段设置").Style(grow)
			ui.Text(func() string {
				if col, ok := m.currentColumn(); ok {
					return col.Letter + " 列"
				}
				return ""
			}).Style(s.TextColor(colPrimary))
		})
		ui.DynamicOn(func() editorKey { return editorKey{m.book.Get(), m.key.Get()} }, func(k editorKey) {
			col, ok := m.peekColumn(k.key)
			switch {
			case !ok:
				ui.Text("选择左侧字段，设置替换规则。").Style(small, muted)
			case col.Covered:
				ui.Text("该列的数据单元格均被合并区域覆盖，无需设置规则。").Style(small, muted)
			default:
				m.ruleForm(col)
			}
		})
	})
}

func (m *Model) ruleForm(col synth.Column) {
	d := m.draft
	ui.Column().OnShortcut(ui.Cmd, ui.KeyEnter, m.applyAndContinue).Children(func() {
		ui.Text(col.Name).Style(s.FontSize(19), strong)
		meta := fmt.Sprintf("%s · %d 个非空值", typeNames[col.Type], col.NonEmpty)
		if col.FormulaCount > 0 {
			meta += fmt.Sprintf(" · %d 个原公式", col.FormulaCount)
		}
		ui.Text(meta).Style(small, muted, s.Margin(6, 0, 4, 0))

		ui.Text("替换方式").Style(fieldLabel)
		m.kindPicker(col)
		ui.Column().Style(s.Gap(0)).Children(func() {
			ui.DynamicOn(d.kind.Get, func(kind string) { m.ruleOptions(col, kind) })
		})

		// Live examples of the draft.
		ui.Row().Style(s.Wrap(true), s.GapX(6), s.GapY(4), s.Margin(14, 0, 0, 0), tiny).
			Hidden(func() bool { v := d.samples.Get(); return v.text == "" && len(v.values) == 0 }).
			Children(func() {
				ui.Show(func() bool { return len(d.samples.Get().values) > 0 }, func() {
					ui.Text("示例").Style(strong)
					type item struct {
						i int
						v string
					}
					ui.For(func() []item {
						var out []item
						for i, v := range d.samples.Get().values {
							out = append(out, item{i, v})
						}
						return out
					}, func(it item) int { return it.i }, func(it item) {
						ui.Text(it.v).Style(sampleChip)
					})
				}, func() {
					ui.Text(func() string { return d.samples.Get().text }).
						Style(muted, s.When(func() bool { return d.samples.Get().failed }, errText))
				})
			})

		ui.Text(func() string {
			if e := d.err.Get(); e != "" {
				return e
			}
			if is := m.issue.Get(); is.Key == col.Key {
				return is.Message
			}
			return ""
		}).Style(small, errText, s.Margin(12, 0, 0, 0)).Role(ui.RoleAlert).
			Hidden(func() bool { return d.err.Get() == "" && m.issue.Get().Key != col.Key })

		ui.Column().Style(s.Gap(8), s.Margin(18, 0, 0, 0)).Children(func() {
			button("应用并确认", primaryLook, s.Width(s.Fill)).Tooltip("Ctrl+Enter").OnClick(m.applyAndContinue)
			ui.Row().Style(s.Gap(14)).Children(func() {
				button("应用，稍后确认", textButton).OnClick(func() { m.applyRule(false) })
				button("放弃修改", textButton).Hidden(func() bool { return !m.dirty.Get() }).OnClick(func() {
					m.resetDraft()
					m.kindEl.Focus()
				})
			})
		})
		ui.Text("有未应用的修改。").Style(small, s.TextColor(s.Hex("#286546")), s.Margin(10, 0, 0, 0)).
			Role(ui.RoleStatus).Hidden(func() bool { return !m.dirty.Get() })
	})
}

// kindPicker chooses the kind of the draft, in groups, the kinds that do
// not suit the column disabled, with why.
func (m *Model) kindPicker(col synth.Column) {
	d := m.draft
	sel := ui.SelectBase(d.kind)
	sel.Trigger.Label("替换方式").Ref(&m.kindEl).Style(selectTrigger).Children(func() {
		ui.Text(func() string { return kindNames[d.kind.Get()] }).Style(grow, s.SingleLine(true), s.FontSize(12))
		ui.Text("▾").Style(muted)
	})
	sel.Popup(func(panel ui.Element) {
		panel.Style(menuPanel)
		option := func(kind string) {
			var disabled bool
			note := ui.Untrack(func() string {
				var n string
				disabled, n = m.kindAvailability(kind, col)
				return n
			})
			label := kindNames[kind]
			if note != "" {
				label += "（" + note + "）"
			}
			item := sel.Item(kind).Label(label).Style(menuOption, s.FontSize(12))
			if disabled && d.kind.Peek() != kind {
				item.Disabled(true)
			}
			item.Children(func() {
				ui.Text(func() string {
					if d.kind.Get() == kind {
						return "✓"
					}
					return ""
				}).Style(s.Width(12), s.NoShrink(true))
				ui.Text(label)
			})
		}
		option("pending")
		for _, g := range kindGroups {
			ui.Text(g.label).Style(menuGroup)
			for _, kind := range g.kinds {
				option(kind)
			}
		}
	})
}

// field labels the control fn makes.
func field(label string, fn func()) {
	ui.Text(label).Style(fieldLabel)
	fn()
}

// floatField edits a number typed freely, as an input of any step. The
// draft holds the text, so a number that does not read keeps the rule
// from being applied (draft.numberError).
func floatField(label string, text *ui.Signal[string]) {
	ui.Column().Style(grow).Children(func() {
		ui.Text(label).Style(fieldLabel)
		ui.TextInput(text).Keyboard(ui.KeyboardDecimal).Label(label).Style(s.Width(s.Fill), s.FontSize(12))
		ui.Text("请输入数字").Style(tiny, errText).Hidden(func() bool { _, err := parseNumber(text.Get()); return err == nil })
	})
}

func formatNumber(x float64) string { return strconv.FormatFloat(x, 'f', -1, 64) }

func parseNumber(t string) (float64, error) { return strconv.ParseFloat(strings.TrimSpace(t), 64) }

// numberError says which typed bound of a random number does not read as
// a number, or is empty when they all do or the kind has none.
func (d *draft) numberError() string {
	if d.kind.Get() != "number" {
		return ""
	}
	for _, b := range []struct {
		label string
		text  *ui.Signal[string]
	}{{"最小值", d.minText}, {"最大值", d.maxText}} {
		if _, err := parseNumber(b.text.Get()); err != nil {
			return b.label + "请输入数字。"
		}
	}
	return ""
}

func intField(label string, v *ui.Signal[float64], lo, hi float64) {
	ui.Column().Style(grow).Children(func() {
		ui.Text(label).Style(fieldLabel)
		ui.NumberInput(v, lo, hi, 1).Label(label)
	})
}

var idLike = regexp.MustCompile(`(?i)(id$|编号|代码|code)`)

// ruleOptions makes the parameters of kind for col.
func (m *Model) ruleOptions(col synth.Column, kind string) {
	d := m.draft
	switch kind {
	case "pending":
		hintText("ID 与公式需要明确配置。请选择规则后再确认。").Style(s.Margin(9, 0, 0, 0))
	case "text":
		field("测试文本前缀", func() { ui.TextInput(d.prefix).Label("测试文本前缀") })
		hintText("按“前缀_列字母_行号”生成，原文字不复制。").Style(s.Margin(9, 0, 0, 0))
	case "number":
		ui.Row().Style(s.Gap(10), s.Align(s.Start)).Children(func() {
			floatField("最小值", d.minText)
			floatField("最大值", d.maxText)
		})
		intField("小数位", d.decimals, 0, 6)
	case "id":
		field("测试 ID 前缀", func() { ui.TextInput(d.prefix).Placeholder("TEST").Label("测试 ID 前缀") })
		ui.Checkbox(d.numericID, "使用数值型 ID").Style(s.Margin(16, 0, 0, 0), s.FontSize(12))
		hintText("主键必须唯一。跨表引用请选择“关联主键”。数值型 ID 使用新的 12 位编号；文本 ID 包含随机前缀。").Style(s.Margin(9, 0, 0, 0))
	case "foreign":
		m.references(col, m.isPrimaryKey, "还没有可选的主键。请先把被引用的列设为“主键（唯一映射）”，再回到这里选择。", func(c synth.Column) bool {
			r := m.ruleFor(c.Key)
			return c.FormulaCount == 0 && r.Kind != "id" && (idLike.MatchString(c.Name) || r.Kind == "pending")
		})
		hintText("根据原值查找目标主键，再使用相同的虚构 ID。找不到关联时停止导出。原字段与目标主键的类型需一致。").Style(s.Margin(9, 0, 0, 0))
	case "enum":
		field("枚举数据类型", func() {
			ui.SelectNamed(d.valueType, []string{"text", "number", "bool"}, func(v string) string {
				return map[string]string{"text": "文本", "number": "数值", "bool": "布尔"}[v]
			}).Label("枚举数据类型").Style(s.Width(s.Fill))
		})
		field("可交付的枚举值，每行一个", func() {
			ui.TextArea(d.values).OnSubmit(m.applyAndContinue).Label("可交付的枚举值").Style(s.Width(s.Fill), s.MinHeight(120), s.FontSize(12))
		})
		hintText(func() string {
			return fmt.Sprintf("原列有 %d 个不同取值（不显示具体内容），当前已填写 %d 个。循环生成各类别，不保留原类别占比。布尔值填写 true / false。请填写允许下游看到的业务枚举。",
				col.Distinct, len(splitLines(d.values.Get())))
		}).Style(s.Margin(9, 0, 0, 0))
	case "date":
		field("开始日期", func() { ui.DateInput(d.start).Label("开始日期").Style(s.Width(s.Fill)) })
		field("结束日期", func() { ui.DateInput(d.end).Label("结束日期").Style(s.Width(s.Fill)) })
	case "after":
		m.references(col, m.isBaseDate(col), "本表还没有设为“随机日期”的字段。请先设置同一行的基准日期。", func(c synth.Column) bool {
			return c.Sheet == col.Sheet && c.Type == "date"
		})
		ui.Row().Style(s.Gap(10), s.Align(s.Start)).Children(func() {
			intField("最少间隔天数", d.min, 0, 36500)
			intField("最多间隔天数", d.max, 0, 36500)
		})
		hintText("在同一行的基准日期之后生成，允许 0 天。不保留原始日期间隔。").Style(s.Margin(9, 0, 0, 0))
	case "formula":
		field("新的 Excel 公式", func() {
			ui.TextArea(d.expression).OnSubmit(m.applyAndContinue).Label("新的 Excel 公式").Style(s.Width(s.Fill), s.MinHeight(90), mono, s.FontSize(12))
		})
		hintText("用 {列字母} 引用同一行。例如 ROUND({C}*{D},2)。列字母以原表为准。可用 SUM、ROUND、IF、MIN、MAX 等常用函数。先在本机重算校验，失败时停止导出。").Style(s.Margin(9, 0, 0, 0))
	case "source_formula":
		hintText("该列原公式将保留，并使用虚构值重新计算。请检查本地原文件中的全部公式和数字常量。含文本常量、外部链接、结构化引用及未支持函数的公式会被拒绝。").Style(s.Margin(9, 0, 0, 0))
		ui.Text(strings.Join(col.FormulaSamples, "\n")).Style(formulaBox)
		hintText("上方最多展示 3 个公式样例，不代表该列全部公式。").Style(s.Margin(9, 0, 0, 0))
	case "name":
		hintText("生成“测试人员000001”等明确的虚构姓名，不依赖姓名识别模型。").Style(s.Margin(9, 0, 0, 0))
	case "address":
		hintText("生成“测试市测试区测试路…”地址。此格式便于开发，不能用于真实行政区划校验。").Style(s.Margin(9, 0, 0, 0))
	case "phone":
		hintText("生成 11 位、000 开头的测试号码。不会生成可拨打的正常手机号；真实手机号校验逻辑需要另备测试用例。").Style(s.Margin(9, 0, 0, 0))
	case "email":
		hintText("生成 test000001@example.invalid，保留邮箱结构。").Style(s.Margin(9, 0, 0, 0))
	case "bool":
		hintText("独立生成 true / false，可能与原布尔值偶然相同。不保留原比例或与状态的关联。").Style(s.Margin(9, 0, 0, 0))
	case "typed":
		hintText("分别生成数值、布尔、日期或文本。混合列中的公式不会复制；若需要计算，请单独配置公式规则。").Style(s.Margin(9, 0, 0, 0))
	case "keep":
		ui.Text("逐行保留该列原值及空值。预览和导出会包含原始数据，请确认这些值允许交付。含公式的列请使用公式规则。").Style(warnHint, s.Margin(9, 0, 0, 0))
	case "blank":
		hintText("数据区域全部置空，表头保留。").Style(s.Margin(9, 0, 0, 0))
	}
}

// references chooses the column the draft refers to among those ok
// takes, or, while there are none, offers to go to the candidates.
func (m *Model) references(col synth.Column, ok func(synth.Column) bool, missing string, candidate func(synth.Column) bool) {
	d := m.draft
	keys := func(cols []synth.Column) []string {
		var out []string
		for _, c := range cols {
			out = append(out, c.Key)
		}
		return out
	}
	options := ui.NewMemoFunc(func() []string { return keys(m.referenceColumns(col, ok)) }, slices.Equal)
	ui.Show(func() bool { return len(options.Get()) == 0 }, func() {
		ui.Text(missing).Style(warnHint, s.Margin(9, 0, 0, 0))
		jumps := ui.NewMemoFunc(func() []string {
			out := keys(m.referenceColumns(col, candidate))
			return out[:min(len(out), 4)]
		}, slices.Equal)
		ui.Column().Style(s.Gap(2), s.Margin(6, 0, 0, 0)).Children(func() {
			ui.For(jumps, func(k string) string { return k }, func(k string) {
				target, _ := m.peekColumn(k)
				button("转到 "+columnLabel(target), textButton, s.FontSize(12), s.Justify(s.Start)).OnClick(func() {
					m.guardDirty(func() { m.focusField(target) })
				})
			})
		})
	}, func() {
		field("基准字段", func() {
			ui.SelectNamed(d.reference, func() []string { return append([]string{""}, options.Get()...) }, func(k string) string {
				if k == "" {
					return "请选择"
				}
				c, _ := m.column(k)
				return columnLabel(c)
			}).Label("基准字段").Style(s.Width(s.Fill))
		})
	})
}
