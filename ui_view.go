package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"local/excel-synth/internal/synth"
)

var (
	root      = s.Of(fill, s.Background(colWindow), s.Gap(0))
	topbar    = s.Of(s.Height(66), s.NoShrink(true), s.Padding(0, 32), s.Background(colPrimary), s.Justify(s.SpaceBetween))
	stepsBar  = s.Of(s.Height(53), s.NoShrink(true), s.Padding(0, 32), s.Gap(15), s.Background(colSide), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colLine), s.FontSize(13))
	stepOn    = s.Of(s.Background(s.Hex("#e1f1f4")), s.Radius(16), s.Padding(5, 12), s.TextColor(colDark), s.FontWeight(s.Bold))
	stepOff   = s.Of(s.Padding(5, 0), s.TextColor(s.Hex("#6a808b")))
	sidePanel = s.Of(s.Width(208), s.NoShrink(true), s.Padding(23, 17), s.Background(colSide), s.BorderWidth(0, 1, 0, 0), s.BorderColor(colLine))
	content   = s.Of(grow, s.Background(s.Hex("#ffffff")), s.Gap(0))
	sheetRow  = s.Of(s.Align(s.Start), s.Gap(8), s.Padding(13, 10), s.Margin(3, -5), s.Radius(6), s.BorderWidth(1), s.BorderColor(s.Transparent))
	sheetOn   = s.Of(s.Background(colTint), s.BorderColor(colTintLine))
	tabStyle  = s.Of(s.Padding(12, 0), s.FontSize(12), s.FontWeight(s.Semibold), s.TextColor(colMuted), s.Gap(7),
		s.BorderWidth(0, 0, 2, 0), s.BorderColor(s.Transparent), s.Direction(s.Horizontal), s.Align(s.Center),
		s.Checked(s.TextColor(colPrimary), s.BorderColor(colPrimary)))
	countPill  = s.Of(s.FontSize(10), s.Background(s.Hex("#e7f0f3")), s.Padding(1, 6), s.Radius(8))
	letterBox  = s.Of(s.Width(22), s.Height(22), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), s.BorderColor(s.Hex("#d7e2e6")), s.Radius(3), s.FontSize(10), s.TextColor(s.Hex("#68818b")), s.Background(s.Hex("#ffffff")))
	note       = s.Of(s.Margin(18, 24), s.Padding(14, 16), s.BorderWidth(0, 0, 0, 3), s.BorderColor(s.Hex("#d5e3e8")), s.Background(s.Hex("#f7fafb")), s.Gap(6))
	batchBar   = s.Of(s.Margin(12, 24, 0, 24), s.Padding(8, 12), s.Gap(10), s.Background(s.Hex("#edf5f7")), s.BorderWidth(1), s.BorderColor(colTintLine), s.Radius(6), s.FontSize(12), s.Wrap(true))
	chip       = s.Of(s.Padding(5, 12), s.FontSize(12), s.Radius(14), s.BorderWidth(1), s.BorderColor(colField), s.Background(s.Hex("#ffffff")), s.TextColor(s.Hex("#314e59")))
	chipOn     = s.Of(s.Background(colPrimary), s.BorderColor(colPrimary), s.TextColor(s.Hex("#ffffff")), s.Hover(s.Background(colDark)))
	cellStyle  = s.Of(s.Padding(12, 14), s.FontSize(11), s.NoWrap(true), s.MaxWidth(280), s.BorderWidth(0, 1, 1, 0), s.BorderColor(colLine))
	headCell   = s.Of(cellStyle, s.Background(s.Hex("#f5f8f9")), s.TextColor(s.Hex("#5b7480")), s.FontWeight(s.Medium))
	reviewBar  = s.Of(s.NoShrink(true), s.Padding(14, 24, 14, 230), s.Background(s.Hex("#ffffff")), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colLine), s.Gap(8))
	actionBar  = s.Of(s.NoShrink(true), s.MinHeight(72), s.Padding(14, 26), s.Gap(15), s.Background(colSide), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colLine))
	busyCard   = s.Of(s.Background(s.Hex("#ffffff")), s.Radius(10), s.Padding(32, 40), s.MinWidth(280), s.Gap(14), s.Align(s.Start),
		s.Shadow(s.BoxShadow{Y: 16, Blur: 70, Color: s.RGBA(24, 52, 67, 0.19)}))
	dialogText = s.Of(s.FontSize(13), s.LineHeight(1.9), s.Margin(14, 0, 22, 0))
)

// view is the window's view: it runs once.
func (m *Model) view() {
	c := ui.Current()
	m.ctx = c
	c.SetTheme(theme())

	m.watchState()
	ui.Shortcut(ui.Cmd, ui.KeyS, m.saveRules)
	ui.Shortcut(0, ui.KeyF8, func() {
		if m.step.Peek() == stepRules && m.busy.Peek() == "" {
			m.gotoNextPending()
		}
	})

	ui.Column().Style(root).OnFileDrop(m.dropFiles).Children(func() {
		m.topbar()
		m.steps()
		m.welcome()
		m.workspace()
		m.reviewPanel()
		m.actionBar()
		m.busyOverlay()
	})
	m.dialogs()
}

// watchState keeps derived state in step with what it follows.
func (m *Model) watchState() {
	// The draft starts again from the stored rule as the field or its rule changes.
	ui.Watch(func() string {
		b := m.book.Get()
		if b == nil {
			return ""
		}
		return fmt.Sprintf("%p\x00%s\x00%s", b, m.key.Get(), ruleJSON(m.ruleFor(m.key.Get()), true))
	}, func(_, _ string) { m.resetDraft() })
	// The examples follow the draft; a changed draft clears its last error.
	ui.Watch(func() string { return m.key.Get() + "\x00" + m.draft.numberError() + "\x00" + ruleJSON(m.draftRule(), false) }, func(_, prev string) {
		if prev != "" {
			m.draft.err.Set("")
		}
		m.scheduleSamples()
	})
	// The table's choice is the field edited, once its draft is applied or given up.
	ui.Watch(m.key.Get, func(k, _ string) { m.tableKey.Set(k) })
	ui.Watch(m.tableKey.Get, func(k, _ string) {
		if k == "" || k == m.key.Peek() {
			return
		}
		if !m.dirty.Peek() {
			m.key.Set(k)
			return
		}
		m.tableKey.Set(m.key.Peek())
		m.guardDirty(func() { m.key.Set(k) })
	})
	// The tabs move between the steps: rules are step 2, a preview made is step 3.
	ui.Watch(m.tab.Get, func(t, _ int) {
		switch {
		case t == tabRules && m.step.Peek() == stepPreview:
			m.step.Set(stepRules)
		case t == tabPreview && m.step.Peek() == stepRules && m.result.Peek() != nil:
			m.step.Set(stepPreview)
		}
	})
}

func (m *Model) topbar() {
	ui.Row().Style(topbar).Children(func() {
		ui.Row().Style(s.Gap(12)).Children(func() {
			ui.Box().Style(s.Width(32), s.Height(32), s.Columns(s.Repeat(2, s.Fr(1))), s.Gap(4)).Children(func() {
				for _, c := range []string{"#ffffff", "#b1ccd4", "#e0aa50", "#7fb2bf"} {
					ui.Box().Style(s.Background(s.Hex(c)), s.Radius(2))
				}
			})
			ui.Text("替明").Style(s.FontSize(25), s.FontWeight(s.Bold), s.LetterSpacing(2), s.TextColor(s.Hex("#ffffff")), s.Margin(0, 6, 0, 0))
			ui.Text("Excel 测试数据生成器").Style(s.FontSize(13), s.TextColor(s.Hex("#e1f1f4")))
		})
		ui.Row().Style(s.Gap(8), s.FontSize(12), s.TextColor(s.Hex("#e1f1f4"))).Children(func() {
			ui.Box().Style(s.Width(7), s.Height(7), s.Radius(4), s.Background(s.Hex("#b7e9d3")))
			ui.Text("仅在本机处理")
		})
	})
}

func (m *Model) steps() {
	ui.Row().Style(stepsBar).Role(ui.RoleNavigation).Label("处理流程").Children(func() {
		for i, name := range []string{"1 选择工作簿", "2 确认替换规则", "3 预览并导出"} {
			if i > 0 {
				ui.Text("/").Style(s.TextColor(s.Hex("#b5c4cc")))
			}
			ui.Text(name).Style(stepOff, s.When(func() bool { return m.step.Get() == i+1 }, stepOn))
		}
	})
}

/* ---------- step 1 ---------- */

func (m *Model) welcome() {
	ui.ScrollView().Style(grow, s.Padding(48, 80)).Hidden(func() bool { return m.step.Get() != stepWorkbook }).Children(func() {
		ui.Row().Style(s.Gap(55), s.Align(s.Center), s.Grow(1)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.MaxWidth(500), s.Gap(0)).Children(func() {
				ui.Text("交付结构，使用虚构数据").Style(s.FontSize(13), s.FontWeight(s.Bold), s.TextColor(colPrimary), s.Margin(0, 0, 18, 0))
				ui.Text("让开发者理解业务，\n无需接触真实记录。").Style(s.FontSize(36), s.FontWeight(s.Semibold), s.LineHeight(1.5), s.Margin(0, 0, 20, 0))
				ui.Text("按字段生成测试值，保留主键关联、日期先后和计算逻辑。处理完成后，导出一份新的 Excel。").Style(s.FontSize(14), s.LineHeight(1.9), muted, s.MaxWidth(440))
				ui.Row().Style(s.Gap(12), s.Margin(30, 0, 18, 0)).Children(func() {
					ui.Text("表头所在行").Style(s.FontSize(12))
					ui.NumberInput(m.headerRow, 1, 100, 1).Label("表头所在行")
					var open ui.Element
					button("选择 Excel 文件", primaryLook).Ref(&open).OnClick(func() { m.openWorkbook(int(m.headerRow.Peek())) })
					m.firstOpen = open
				})
				button("打开虚构演示，查看关联与公式", textButton, s.AlignSelf(s.Start)).OnClick(m.openDemo)
				ui.Text("支持 .xlsx，最大 32 MB，最多 20 万个单元格。也可以把文件拖到这个窗口。\n每张表需使用同一表头行，合并区域不可跨过表头进入数据区。导入后也可以修改表头行。").
					Style(s.FontSize(11), s.LineHeight(1.8), muted, s.Margin(25, 0, 0, 0))
			})
			m.exampleSheet()
		})
	})
}

// exampleSheet is the welcome page's picture of a generated sheet.
func (m *Model) exampleSheet() {
	ui.Column().Style(s.Grow(1), s.Basis(0), s.MaxWidth(560), s.Gap(0), s.Background(s.Hex("#ffffff")), s.BorderWidth(1), s.BorderColor(s.Hex("#cbdadf")),
		s.Radius(10), s.Overflow(s.Clip), s.Shadow(s.BoxShadow{Y: 12, Blur: 36, Color: s.RGBA(38, 62, 71, 0.05)})).Label("测试数据示例").Children(func() {
		ui.Row().Style(s.Padding(20, 24), s.Justify(s.SpaceBetween), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colLine), s.FontSize(13), strong).Children(func() {
			ui.Text("订单 / 生成示例")
			ui.Text("虚构数据").Style(s.FontSize(11), s.FontWeight(s.Regular), s.Background(s.Hex("#eef5f3")), s.TextColor(s.Hex("#2b6c58")),
				s.BorderWidth(1), s.BorderColor(s.Hex("#d7e7df")), s.Padding(3, 7), s.Radius(4))
		})
		rows := [][]string{{"客户 ID", "数量", "单价", "总金额"}, {"TEST_C001", "3", "28.50", "85.50"}, {"TEST_C002", "5", "16.00", "80.00"}, {"TEST_C001", "2", "45.00", "90.00"}}
		ui.Box().Style(s.Columns(s.Repeat(4, s.Fr(1))), s.FontSize(12)).Children(func() {
			for i, row := range rows {
				for j, v := range row {
					st := s.Of(s.Padding(16, 18), s.BorderWidth(0, 0, 1, 0), s.BorderColor(s.Hex("#e8eef0")))
					switch {
					case i == 0:
						st = s.Of(st, s.Background(s.Hex("#f6f9fa")), s.TextColor(colMuted))
					case j == 3:
						st = s.Of(st, s.Background(s.Hex("#f1f7f8")), s.TextColor(colPrimary), s.FontWeight(s.Semibold))
					}
					ui.Text(v).Style(st)
				}
			}
		})
		ui.Row().Style(s.Gap(13), s.Padding(24, 24, 30, 24)).Children(func() {
			ui.Box().Style(s.Width(28), s.Height(28), s.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
				var path ui.Path
				path.MoveTo(r.X+1, r.Y).LineTo(r.X+1, r.Y+r.H-1).LineTo(r.X+r.W-4, r.Y+r.H-1)
				p.StrokePath(&path, 2, s.Hex("#6c9eab"))
				p.Fill(ui.Rect{X: r.X + r.W - 6, Y: r.Y + r.H - 4.5, W: 7, H: 7}, colPrimary, 3.5)
			})
			ui.Column().Style(s.Gap(7)).Children(func() {
				ui.Text("同一客户，始终关联同一测试 ID").Style(s.FontSize(12), strong)
				ui.Text("金额根据生成的数量和单价重新计算。").Style(s.FontSize(11), muted)
			})
		})
		ui.Text("原文件只读使用，输出文件重新创建。").Style(s.Padding(12, 24), s.Background(colSide), s.BorderWidth(1, 0, 0, 0), s.BorderColor(colLine), s.FontSize(11), s.TextColor(s.Hex("#6a808b")))
	})
}

/* ---------- step 2 and 3: the workspace ---------- */

func (m *Model) workspace() {
	ui.Row().Style(grow, s.Align(s.Stretch), s.Gap(0)).Hidden(func() bool { return m.step.Get() == stepWorkbook }).Children(func() {
		m.sheetsPanel()
		m.contentPanel()
		m.editorPanel()
	})
}

func (m *Model) sheetsPanel() {
	ui.ScrollView().Style(sidePanel).Children(func() {
		ui.Row().Style(s.FontSize(12), muted).Children(func() {
			ui.Text("工作簿").Style(grow)
			button("更换", textButton, s.FontSize(12)).Tooltip("选择另一个 Excel 文件，使用下方的表头行").
				OnClick(func() { m.openWorkbook(int(m.reloadRow.Peek())) })
		})
		ui.Text(func() string {
			if b := m.book.Get(); b != nil {
				return b.Name
			}
			return ""
		}).Style(s.FontSize(13), strong, s.Margin(13, 0, 18, 0))
		ui.Column().Style(s.Padding(10), s.BorderWidth(1), s.BorderColor(colLine), s.Radius(6), s.Background(s.Hex("#ffffff")), s.Gap(6), s.Margin(0, 0, 20, 0)).Children(func() {
			ui.Text("表头所在行").Style(s.FontSize(11), muted)
			ui.Row().Style(s.Gap(8)).Children(func() {
				ui.NumberInput(m.reloadRow, 1, 100, 1).Label("工作区表头所在行").OnShortcut(0, ui.KeyEnter, m.reloadHeader).Style(s.Grow(1), s.MinWidth(0))
				button("重新读取", textButton, s.FontSize(12), s.NoShrink(true)).Hidden(m.demo).OnClick(m.reloadHeader)
			})
			ui.Text(func() string {
				if m.demo.Get() {
					return "虚构演示固定使用第 1 行表头；点击“更换”时按此行读取新文件。"
				}
				return "修改后点击“重新读取”，无需重新选择文件。"
			}).Style(s.FontSize(10), s.LineHeight(1.6), muted)
		})
		ui.Text("勾选需要交付的工作表").Style(s.FontSize(12), muted, s.Margin(0, 0, 6, 0))
		ui.For(func() []synth.Sheet {
			if b := m.book.Get(); b != nil {
				return b.Sheets
			}
			return nil
		}, func(sh synth.Sheet) string { return sh.Name }, m.sheetItem)
		ui.Column().Style(s.Gap(9), s.Margin(28, 0, 0, 0)).Children(func() {
			button("保存规则", secondaryLook, s.FontSize(12), s.Padding(8)).Tooltip("Ctrl+S").OnClick(m.saveRules)
			button("导入规则", secondaryLook, s.FontSize(12), s.Padding(8)).OnClick(m.loadRules)
			button("打开虚构演示", textButton, s.FontSize(11), s.AlignSelf(s.Start)).OnClick(m.openDemo)
		})
		ui.Text("表名、列名和行数会保留。隐藏工作表默认不导出，可手动选择。").Style(s.FontSize(11), s.LineHeight(1.8), muted, s.Margin(22, 0, 0, 0))
	})
}

func (m *Model) sheetItem(sh synth.Sheet) {
	ui.Row().Style(sheetRow, s.When(func() bool { return m.sheet.Get() == sh.Name }, sheetOn)).Children(func() {
		m.guardedCheckbox("", "导出 "+sh.Name, func() bool { return m.included(sh.Name) }, func(on bool) { m.setSheetIncluded(sh.Name, on) })
		ui.Column().Style(grow, s.Gap(4), s.Cursor(s.CursorPointer)).Focusable().Role(ui.RoleButton).Label("配置 "+sh.Name).
			OnClick(func() { m.showSheet(sh.Name) }).Children(func() {
			ui.Text(sh.Name).Style(s.FontSize(13), strong)
			meta := fmt.Sprintf("%d 行 · %d 列", sh.Rows, len(sh.Columns))
			if sh.Hidden {
				meta += " · 原隐藏表"
			}
			ui.Text(meta).Style(s.FontSize(11), muted)
			progress := func() (string, bool) {
				if !m.included(sh.Name) {
					return "不导出", false
				}
				if n := m.sheetPending(sh); n > 0 {
					return fmt.Sprintf("%d 列待处理", n), true
				}
				return "✓ 已完成", false
			}
			ui.Text(func() string { t, _ := progress(); return t }).Style(s.FontSize(11), s.FontWeight(s.Semibold), muted,
				s.When(func() bool { _, pending := progress(); return pending }, s.TextColor(s.Hex("#865310"))))
		})
	})
}

// guardedCheckbox shows read, and asks write to change it, which may not
// happen: it waits for the draft to be applied or given up.
func (m *Model) guardedCheckbox(label, name string, read func() bool, write func(bool)) ui.Element {
	v := ui.NewSignal(false)
	ui.Watch(read, func(x, _ bool) { v.Set(x) })
	cb := ui.Checkbox(v, label).OnChange(func() {
		want := v.Peek()
		v.Set(!want)
		write(want)
	})
	if name != "" {
		cb.Label(name)
	}
	return cb
}

func (m *Model) contentPanel() {
	ui.Column().Style(content).Children(func() {
		ui.Row().Style(s.Padding(24, 24, 20, 24), s.Gap(12)).Children(func() {
			ui.Column().Style(grow, s.Gap(5)).Children(func() {
				ui.Text(m.sheet).Style(s.FontSize(21), strong)
				ui.Text(func() string {
					sh, ok := m.currentSheet()
					if !ok {
						return ""
					}
					t := fmt.Sprintf("%d 条数据 · %d 个字段", sh.Rows, len(sh.Columns))
					if !m.included(sh.Name) {
						t += " · 当前表不导出"
					}
					return t
				}).Style(s.FontSize(12), muted)
			})
			button("确认本表普通建议", secondaryLook, s.FontSize(11), s.Padding(8, 10)).Tooltip("确认当前工作表中尚未确认的普通字段建议").
				OnClick(func() { m.confirmSuggested([]string{m.sheet.Peek()}, "当前工作表") })
			button("确认全部表", secondaryLook, s.FontSize(11), s.Padding(8, 10)).Tooltip("确认所有导出工作表中尚未确认的普通字段建议").
				OnClick(func() { m.confirmSuggested(m.config.Peek().Sheets, "全部导出工作表") })
		})
		tabs := ui.TabsBase(m.tab)
		tabs.List.Style(s.Direction(s.Horizontal), s.Gap(24), s.Padding(0, 24), s.BorderWidth(0, 0, 1, 0), s.BorderColor(colLine)).Label("配置与预览").Children(func() {
			tabs.Tab().Label("字段规则").Style(tabStyle).Children(func() {
				ui.Text("字段规则")
				ui.Text(func() string {
					sh, _ := m.currentSheet()
					done, total := 0, 0
					for _, col := range sh.Columns {
						if col.Covered {
							continue
						}
						total++
						if _, st := m.state(col); isDone(st) {
							done++
						}
					}
					return fmt.Sprintf("%d/%d", done, total)
				}).Style(countPill)
			})
			tabs.Tab().Label("生成预览").Style(tabStyle).Children(func() { ui.Text("生成预览") })
		})
		m.rulesView()
		m.previewView()
	})
}

func (m *Model) rulesView() {
	ui.Column().Style(grow, s.Gap(0)).Hidden(func() bool { return m.tab.Get() != tabRules }).Children(func() {
		ui.Row().Style(batchBar).Hidden(func() bool { return m.picked.Len() == 0 }).Children(func() {
			ui.Text(func() string { return fmt.Sprintf("已选 %d 个字段", m.picked.Len()) })
			ui.SelectNamed(m.batchKind, batchKinds, func(k string) string { return kindNames[k] }).Label("批量设置的替换方式").Style(s.FontSize(12), s.Padding(6, 8))
			button("设为并确认", primaryLook, s.FontSize(12), s.Padding(6, 10)).OnClick(m.batchApply)
			button("确认所选", secondaryLook, s.FontSize(12), s.Padding(6, 10)).OnClick(m.batchConfirm)
			button("清除选择", textButton, s.FontSize(12)).OnClick(func() { m.picked.Clear() })
		})
		items := ui.NewMemoFunc(func() []synth.Column { sh, _ := m.currentSheet(); return sh.Columns }, nil)
		cols := []ui.TableColumn{
			{ID: "pick", Width: 44, Fixed: true},
			{Title: "字段", MinWidth: 160},
			{Title: "原始类型", Width: 96},
			{Title: "替换方式", MinWidth: 170},
			{Title: "确认状态", Width: 120},
		}
		m.tableEl = ui.Table(items, func(c synth.Column) string { return c.Key }, cols, m.fieldCell).
			Select(m.tableKey).RowHeight(44).Label("字段").
			RowLabel(func(c synth.Column) string { return c.Name }).
			OnActivate(func(synth.Column) { m.kindEl.Focus() }).
			HeaderCell(func(cell ui.Element, col int) {
				if col != 0 {
					return
				}
				cell.Children(func() {
					m.pickAllBox()
				})
			})
		// The chosen field shows in a light tint, as the editor beside it
		// says which one it is, rather than in the solid accent.
		m.tableEl.Rows.SelectionColor(colSelected)
		m.tableEl.Style(grow, s.FontSize(12))
		ui.Column().Style(note).Children(func() {
			ui.Text("关联与公式需明确配置").Style(s.FontSize(12), strong)
			ui.Text("ID 字段请选择主键或关联。枚举值由你填写；含文本常量的原公式需要重写，避免带出真实内容。勾选左侧方框可批量设置。方向键切换字段，F8 跳到下一处待处理。").
				Style(s.FontSize(11), s.LineHeight(1.8), muted)
		})
	})
}

func (m *Model) pickAllBox() {
	all := ui.NewSignal(false)
	configurable := func() []string {
		sh, _ := m.currentSheet()
		var out []string
		for _, col := range sh.Columns {
			if !col.Covered {
				out = append(out, col.Key)
			}
		}
		return out
	}
	ui.Watch(func() bool {
		keys := configurable()
		return len(keys) > 0 && !slices.ContainsFunc(keys, func(k string) bool { return !m.picked.Has(k) })
	}, func(v, _ bool) { all.Set(v) })
	ui.Checkbox(all, "").Label("选择本表全部可配置字段").OnChange(func() { m.pickAll(all.Peek()) }).
		Disabled(func() bool { return len(configurable()) == 0 })
}

func (m *Model) fieldCell(col synth.Column, i int) {
	switch i {
	case 0:
		if col.Covered {
			return
		}
		v := ui.NewSignal(false)
		ui.Watch(func() bool { return m.picked.Has(col.Key) }, func(x, _ bool) { v.Set(x) })
		ui.Checkbox(v, "").Label("选择 " + col.Name + " 用于批量操作").OnChange(func() { m.picked.Set(col.Key, v.Peek()) })
	case 1:
		ui.Row().Style(s.Gap(10)).Children(func() {
			ui.Box().Style(letterBox).Children(func() { ui.Text(col.Letter) })
			ui.Text(col.Name).Style(s.FontWeight(s.Medium), s.SingleLine(true))
		})
	case 2:
		ui.Text(cmpOr(typeNames[col.Type], col.Type)).Style(s.FontSize(11), s.TextColor(s.Hex("#667b86")))
	case 3:
		ui.Row().Style(s.Gap(6)).Children(func() {
			ui.Text(func() string {
				if col.Covered {
					return "—"
				}
				if name, ok := kindNames[m.ruleFor(col.Key).Kind]; ok {
					return name
				}
				return "尚未配置"
			}).Style(s.SingleLine(true))
			ui.Text("原值").Style(originalTag).Hidden(func() bool { return col.Covered || m.ruleFor(col.Key).Kind != "keep" })
		})
	case 4:
		ui.Text(func() string { label, _ := m.state(col); return label }).Style(s.FontSize(11), s.TextColor(func() s.Color {
			switch _, st := m.state(col); st {
			case "ok":
				return colOK
			case "error":
				return colError
			case "covered":
				return colCovered
			}
			return colPending
		}), s.When(func() bool { _, st := m.state(col); return st == "error" }, s.FontWeight(s.Semibold)))
	}
}

/* ---------- the preview ---------- */

type previewKey struct {
	result *synth.Result
	sheet  string
}

func (m *Model) previewView() {
	ui.Column().Style(grow, s.Gap(0)).Hidden(func() bool { return m.tab.Get() != tabPreview }).Children(func() {
		ui.Row().Style(s.Wrap(true), s.Gap(6), s.Margin(18, 24, 0, 24)).Role(ui.RoleTabList).Label("预览工作表").
			Hidden(func() bool { return m.result.Get() == nil }).Children(func() {
			ui.For(func() []string {
				if r := m.result.Get(); r != nil {
					return previewNames(r)
				}
				return nil
			}, func(n string) string { return n }, func(name string) {
				ui.Button(name).Style(chip, s.When(func() bool { return m.sheet.Get() == name }, chipOn)).OnClick(func() { m.showSheet(name) })
			})
		})
		ui.Text(m.previewSummary).Style(s.Background(colGoodBg), s.Padding(16, 20), s.Margin(18, 24), s.TextColor(colGoodText), s.FontSize(12), s.LineHeight(1.8))
		ui.ScrollView().Style(grow, s.Overflow(s.ScrollBoth), s.Margin(0, 24), s.BorderWidth(1), s.BorderColor(colLine), s.Radius(5)).
			Hidden(func() bool { return m.previewSheet() == nil }).Children(func() {
			ui.DynamicOn(func() previewKey { return previewKey{m.result.Get(), m.sheet.Get()} }, func(k previewKey) { m.previewGrid(k) })
		})
		ui.Text("仅展示前 8 行，导出包含全部行。导出与本次预览使用同一份生成结果。标记“原值”的列包含原始数据。").Style(s.FontSize(12), muted, s.Margin(14, 24))
	})
}

func (m *Model) previewSheet() *synth.PreviewSheet {
	r := m.result.Get()
	if r == nil {
		return nil
	}
	for i := range r.Preview {
		if r.Preview[i].Name == m.sheet.Get() {
			return &r.Preview[i]
		}
	}
	return nil
}

func (m *Model) previewSummary() string {
	r := m.result.Get()
	if r == nil {
		return "尚未生成预览。确认规则后，点击“生成并校验预览”。"
	}
	if m.previewSheet() == nil {
		return "当前工作表未选中，不包含在本次生成结果中。"
	}
	t := fmt.Sprintf("已生成 %d 张表、%d 个非空值。%d 个关联已匹配，%d 个公式已重新计算。", r.Sheets, r.Cells, r.RelationCount, r.FormulaCount)
	if n := len(m.originalColumns(previewNames(r))); n > 0 {
		t += fmt.Sprintf("其中 %d 列原样保留原始数据，已在表头标出。", n)
	}
	return t
}

func previewValue(v any) string {
	switch x := v.(type) {
	case nil:
		return "空值"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

// previewGrid shows the first rows of a generated sheet, its merged cells spanning.
func (m *Model) previewGrid(k previewKey) {
	p := ui.Untrack(m.previewSheet)
	if p == nil {
		return
	}
	sh := ui.Untrack(func() synth.Sheet { x, _ := m.sheetNamed(p.Name); return x })
	original := map[int]bool{}
	for i, col := range sh.Columns {
		if !col.Covered && ui.Untrack(func() string { return m.ruleFor(col.Key).Kind }) == "keep" {
			original[i] = true
		}
	}
	width := len(p.Headers)
	type at struct{ row, col int }
	anchors := map[at]synth.MergeRange{}
	covered := map[at]bool{}
	for _, mg := range p.Merges {
		for r := mg.Row; r < mg.Row+mg.RowSpan; r++ {
			for c := mg.Column; c < mg.Column+mg.ColSpan; c++ {
				if r == mg.Row && c == mg.Column {
					anchors[at{r, c}] = mg
				} else {
					covered[at{r, c}] = true
				}
			}
		}
	}
	cell := func(row, col int, value any, head bool) {
		if covered[at{row, col}] {
			return
		}
		st := []s.Attr{cellStyle, s.ColumnStart(col + 1), s.RowStart(row + 2)}
		if head {
			st = append(st, headCell)
		}
		if mg, ok := anchors[at{row, col}]; ok {
			st = append(st, s.ColumnSpan(mg.ColSpan), s.RowSpan(mg.RowSpan))
		}
		if original[col] && !head {
			st = append(st, s.Background(s.Hex("#fff8ec")))
		}
		if value == nil && !head {
			st = append(st, s.TextColor(s.Hex("#94a6ad")), s.Italic(true))
		}
		ui.Row().Style(st...).Children(func() {
			ui.Text(previewValue(value)).Style(s.SingleLine(true))
			if head && original[col] {
				ui.Text("原值").Style(originalTag, s.Margin(0, 0, 0, 6))
			}
		})
	}
	ui.Box().Style(s.Columns(s.Repeat(width, s.FitContent())), s.Gap(0), s.Align(s.Stretch)).Label("生成预览 "+p.Name).Children(func() {
		for j, h := range p.Headers {
			cell(-1, j, h, true)
		}
		for i, row := range p.Rows {
			for j := 0; j < width; j++ {
				var v any
				if j < len(row) {
					v = row[j]
				}
				cell(i, j, v, false)
			}
		}
	})
}

/* ---------- review and actions ---------- */

func (m *Model) reviewPanel() {
	ui.Column().Style(reviewBar).Hidden(func() bool { return m.step.Get() != stepRules }).Children(func() {
		ui.Row().Style(s.Gap(24), s.FontSize(11)).Children(func() {
			m.guardedCheckbox("保留空值位置", "", func() bool { return m.config.Get().PreserveBlanks },
				func(v bool) { m.setOption(func(c *synth.Config, v bool) { c.PreserveBlanks = v }, v) })
			m.guardedCheckbox("导出保留公式（含新计算缓存）", "", func() bool { return m.config.Get().KeepFormulas },
				func(v bool) { m.setOption(func(c *synth.Config, v bool) { c.KeepFormulas = v }, v) })
		})
		ui.Checkbox(m.reviewed, "我已确认表名、列名、行数、空值位置、保留的列值、枚举及公式常量可交付，并已配置必要的业务关联。").
			Ref(&m.reviewedEl).Style(s.FontSize(11), s.Radius(4), s.Padding(2, 4), s.Margin(0, -4),
			s.When(m.attention, s.Background(colOrigBg))).
			OnChange(func() {
				m.setReviewed(m.reviewed.Peek())
				m.invalidate()
			})
		ui.Text(func() string {
			sheets := m.config.Get().Sheets
			var keep, formulas []string
			for _, col := range m.columns() {
				if !slices.Contains(sheets, col.Sheet) || col.Covered {
					continue
				}
				switch m.ruleFor(col.Key).Kind {
				case "keep":
					keep = append(keep, columnLabel(col))
				case "source_formula":
					formulas = append(formulas, columnLabel(col))
				}
			}
			var parts []string
			if len(keep) > 0 {
				parts = append(parts, "包含原始数据的列："+strings.Join(keep, "、"))
			}
			if len(formulas) > 0 {
				parts = append(parts, "保留原公式常量的列："+strings.Join(formulas, "、"))
			}
			return strings.Join(parts, "。")
		}).Style(s.FontSize(11), s.LineHeight(1.7), s.TextColor(colWarnText)).Hidden(func() bool { return len(m.originalColumns(m.config.Get().Sheets)) == 0 && !m.hasSourceFormulas() })
	})
}

func (m *Model) hasSourceFormulas() bool {
	sheets := m.config.Get().Sheets
	for _, col := range m.columns() {
		if slices.Contains(sheets, col.Sheet) && m.ruleFor(col.Key).Kind == "source_formula" {
			return true
		}
	}
	return false
}

func (m *Model) actionBar() {
	ui.Row().Style(actionBar).Children(func() {
		ui.Column().Style(grow, s.Gap(2)).Children(func() {
			ui.Text(func() string {
				if text, _ := m.blocker(); text != "" {
					return text
				}
				return "可以生成预览"
			}).Style(s.FontSize(13), s.FontWeight(s.Semibold), s.When(func() bool { t, _ := m.blocker(); return t == "" }, s.TextColor(s.Hex("#286546")))).
				Role(ui.RoleStatus).Hidden(func() bool { return m.step.Get() != stepRules })
			ui.Text(m.status).Style(s.FontSize(11), s.LineHeight(1.7), muted, s.MaxWidth(720)).Role(ui.RoleStatus)
		})
		ui.Row().Style(s.Gap(10), s.Wrap(true), s.Justify(s.End)).Children(func() {
			step := func(n int) func() bool { return func() bool { return m.step.Get() != n } }
			button("上一步", secondaryLook).Label(func() string {
				if m.step.Get() == stepPreview {
					return "上一步，返回确认替换规则"
				}
				return "上一步，返回选择工作簿"
			}).Hidden(func() bool { return m.step.Get() == stepWorkbook }).OnClick(m.previousStep)
			button("继续配置当前工作簿", primaryLook).Hidden(func() bool { return m.step.Get() != stepWorkbook || m.book.Get() == nil }).OnClick(m.resumeWorkbook)
			pending := func() bool { return len(m.pendingColumns()) > 0 }
			button("下一处待处理", secondaryLook, s.When(pending, primaryLook)).Tooltip("F8").Hidden(step(stepRules)).
				Disabled(func() bool { return !pending() }).OnClick(m.gotoNextPending)
			blocked := func() bool { t, _ := m.blocker(); return t != "" && m.result.Get() == nil }
			button(func() string {
				if m.result.Get() != nil {
					return "查看预览"
				}
				return "生成并校验预览"
			}, primaryLook, s.When(blocked, secondaryLook, s.Cursor(s.CursorHelp))).Hidden(step(stepRules)).
				Tooltip(func() string {
					if blocked() {
						t, _ := m.blocker()
						return t
					}
					return ""
				}).OnClick(m.generate)
			button("打开所在文件夹", secondaryLook).Hidden(func() bool { return m.step.Get() != stepPreview || m.lastExport.Get() == "" }).OnClick(m.revealExport)
			button("导出测试 Excel", exportLook).Hidden(step(stepPreview)).Disabled(func() bool { return m.result.Get() == nil }).OnClick(m.export)
		})
	})
}

func (m *Model) busyOverlay() {
	ui.Box().Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Bottom(0), s.ZIndex(100), s.Align(s.Center), s.Justify(s.Center),
		s.Background(func() s.Color {
			if m.busyShown.Get() {
				return s.RGBA(32, 56, 68, 0.25)
			}
			return s.Transparent
		})).Hidden(func() bool { return m.busy.Get() == "" }).Role(ui.RoleStatus).Children(func() {
		ui.Column().Style(busyCard, s.Invisible(func() bool { return !m.busyShown.Get() })).Children(func() {
			ui.Row().Style(s.Gap(12)).Children(func() {
				ui.Spinner()
				ui.Text(m.busy).Style(s.FontSize(15), strong)
			})
			ui.Text("较大的工作簿可能需要一些时间。").Style(s.FontSize(12), muted)
		})
	})
}

func (m *Model) dialogs() {
	ui.Dialog(m.errorOpen, func(panel ui.Element) {
		panel.Label("请检查以下问题").Style(s.Width(480), s.Padding(28))
		ui.Text("请检查以下问题").Style(s.FontSize(18), strong)
		ui.Text(m.errorText).Style(dialogText)
		button("返回修改", primaryLook, s.AlignSelf(s.Start)).AutoFocus().OnClick(func() { m.errorOpen.Set(false) })
	})
	// A dismissed choice answers with its last button, as Escape did in the web view.
	ui.Watch(func() *choice { return m.choice.Get() }, func(now, prev *choice) {
		if now == nil && prev != nil && !prev.answered {
			m.answer(prev, prev.Buttons[len(prev.Buttons)-1].ID)
		}
	})
	ui.DialogFor(m.choice, func(ch *choice, panel ui.Element) {
		panel.Label(ch.Title).Style(s.Width(480), s.Padding(28))
		ui.Text(ch.Title).Style(s.FontSize(18), strong)
		ui.Text(ch.Message).Style(dialogText)
		ui.Row().Style(s.Gap(10), s.Wrap(true)).Children(func() {
			for i, b := range ch.Buttons {
				look := secondaryLook
				if b.Primary {
					look = primaryLook
				} else if i == len(ch.Buttons)-1 && len(ch.Buttons) > 2 {
					look = textButton
				}
				el := button(b.Label, look).OnClick(func() { m.answer(ch, b.ID) })
				if i == 0 {
					el.AutoFocus()
				}
			}
		})
	})
}
