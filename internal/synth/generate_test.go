package synth

import (
	"archive/zip"
	"bytes"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func demoForTest(t *testing.T) (*Book, Config) {
	t.Helper()
	b, c, e := Demo()
	if e != nil {
		t.Fatal(e)
	}
	c.Reviewed = true
	return b, c
}
func update(c *Config, key string, change func(*Rule)) {
	for i := range c.Rules {
		if c.Rules[i].Key == key {
			change(&c.Rules[i])
			return
		}
	}
	panic("missing test rule")
}
func output(t *testing.T, r *Result) *excelize.File {
	t.Helper()
	f, e := excelize.OpenReader(bytes.NewReader(r.Bytes))
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { f.Close() })
	return f
}
func mustFail(t *testing.T, b *Book, c Config, contains string) {
	t.Helper()
	_, e := Generate(b, c)
	if e == nil || !strings.Contains(e.Error(), contains) {
		t.Fatalf("wanted error containing %q, got %v", contains, e)
	}
}

func TestKeepOriginalColumnValues(t *testing.T) {
	const sheet = "Sheet1"
	f := excelize.NewFile()
	defer f.Close()
	date1904 := true
	if err := f.SetWorkbookProps(&excelize.WorkbookPropsOptions{Date1904: &date1904}); err != nil {
		t.Fatal(err)
	}
	for axis, value := range map[string]any{
		"A1": "原值", "B1": "计算值",
		"A2": "00123", "A3": 123.5, "A4": true,
		"A5": time.Date(2025, 1, 2, 12, 30, 0, 0, time.UTC),
		"A7": "=1+2",
	} {
		if err := f.SetCellValue(sheet, axis, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.SetCellDefault(sheet, "A3", "123.50000000000001"); err != nil {
		t.Fatal(err)
	}
	if err := f.SetCellFormula(sheet, "B3", "A3*2"); err != nil {
		t.Fatal(err)
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Inspect(buf.Bytes(), "preserve.xlsx", 1)
	if err != nil {
		t.Fatal(err)
	}
	c := b.DefaultConfig()
	c.PreserveBlanks = false
	for i := range c.Rules {
		c.Rules[i].Confirmed = true
	}
	c.Reviewed = true
	update(&c, sheet+"!A", func(r *Rule) { r.Kind = "keep" })
	update(&c, sheet+"!B", func(r *Rule) { r.Kind = "blank" })
	if err := ValidateRule(b, c, Rule{Key: sheet + "!B", Kind: "keep"}); err == nil || !strings.Contains(err.Error(), "含有公式") {
		t.Fatalf("expected a formula-column validation error, got %v", err)
	}
	saved, err := ConfigJSON(c)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := ReadConfig(bytes.NewReader(saved))
	if err != nil {
		t.Fatal(err)
	}
	if imported.Rules[0].Kind != "keep" || imported.Rules[0].Confirmed || imported.Reviewed || bytes.Contains(saved, []byte("00123")) {
		t.Fatalf("unexpected saved rule or imported confirmation state: %s", saved)
	}
	r, err := Generate(b, c)
	if err != nil {
		t.Fatal(err)
	}
	out := output(t, r)
	want := []any{"00123", "123.50000000000001", true, "2025-01-02 12:30:00", nil, "=1+2"}
	for i, expected := range want {
		if got := r.Preview[0].Rows[i][0]; got != expected {
			t.Errorf("preview row %d: want %v, got %v", i+2, expected, got)
		}
		axis := "A" + strconv.Itoa(i+2)
		original, err := f.GetCellValue(sheet, axis, excelize.Options{RawCellValue: true})
		if err != nil {
			t.Fatal(err)
		}
		actual, err := out.GetCellValue(sheet, axis, excelize.Options{RawCellValue: true})
		if err != nil || actual != original {
			t.Errorf("%s: want %q, got %q (%v)", axis, original, actual, err)
		}
	}
	if k, err := out.GetCellType(sheet, "A4"); err != nil || k != excelize.CellTypeBool {
		t.Errorf("A4: expected a boolean cell, got %v (%v)", k, err)
	}
	if formula, err := out.GetCellFormula(sheet, "A7"); err != nil || formula != "" {
		t.Errorf("A7: expected literal text, got formula %q (%v)", formula, err)
	}
}

func TestDemoRelationsDatesAmountsAndFormulaCaches(t *testing.T) {
	b, c := demoForTest(t)
	r, e := Generate(b, c)
	if e != nil {
		t.Fatal(e)
	}
	if r.FormulaCount != 8 || r.RelationCount != 8 {
		t.Fatalf("wrong validation counts: %+v", r)
	}
	f := output(t, r)
	ids := map[string]bool{}
	for i := 2; i <= 4; i++ {
		id, _ := f.GetCellValue("客户", "A"+strconv.Itoa(i))
		if ids[id] || id == "" {
			t.Fatal("IDs must be nonempty and unique")
		}
		ids[id] = true
	}
	for i := 2; i <= 9; i++ {
		row := strconv.Itoa(i)
		ref, _ := f.GetCellValue("订单", "B"+row)
		if !ids[ref] {
			t.Fatal("broken foreign key")
		}
		get := func(col string) float64 {
			v, e := f.GetCellValue("订单", col+row, excelize.Options{RawCellValue: true})
			if e != nil {
				t.Fatal(e)
			}
			n, e := strconv.ParseFloat(v, 64)
			if e != nil {
				t.Fatalf("missing numeric/cache value %s: %q", col, v)
			}
			return n
		}
		qty, price, total := get("C"), get("D"), get("E")
		if qty < 1 || qty > 12 || price < 10 || price > 200 || abs(total-qty*price) > 0.005 {
			t.Fatalf("invalid generated amount: %v * %v != %v", qty, price, total)
		}
		start, end := get("F"), get("G")
		if end < start || end-start > 7 {
			t.Fatal("date order violated")
		}
		formula, _ := f.GetCellFormula("订单", "E"+row)
		if formula == "" {
			t.Fatal("formula not preserved")
		}
	}
	if x, _ := f.GetCellValue("订单", "B2"); x == "101" {
		t.Fatal("original foreign key copied")
	}
}
func abs(n float64) float64 {
	if n < 0 {
		return -n
	}
	return n
}

func TestNewWorkbookDoesNotCarryRawContentOrObjects(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	secret := "PRIVATE_SENTINEL_X9_不应导出"
	_ = f.SetCellStr("Sheet1", "A1", "姓名")
	_ = f.SetCellStr("Sheet1", "A2", secret)
	_ = f.AddComment("Sheet1", excelize.Comment{Cell: "A2", Author: secret, Text: secret})
	_ = f.SetCellHyperLink("Sheet1", "A2", "https://example.invalid/"+secret, "External")
	_ = f.SetDocProps(&excelize.DocProperties{Creator: secret, Description: secret})
	_, _ = f.NewSheet("隐藏资料")
	_ = f.SetCellStr("隐藏资料", "A1", "内容")
	_ = f.SetCellStr("隐藏资料", "A2", secret)
	_ = f.SetSheetVisible("隐藏资料", false)
	buf, e := f.WriteToBuffer()
	if e != nil {
		t.Fatal(e)
	}
	b, e := Inspect(buf.Bytes(), "source.xlsx", 1)
	if e != nil {
		t.Fatal(e)
	}
	c := b.DefaultConfig()
	c.Reviewed = true
	for i := range c.Rules {
		c.Rules[i].Confirmed = true
	}
	r, e := Generate(b, c)
	if e != nil {
		t.Fatal(e)
	}
	z, e := zip.NewReader(bytes.NewReader(r.Bytes), int64(len(r.Bytes)))
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range z.File {
		rd, _ := entry.Open()
		content, _ := io.ReadAll(rd)
		rd.Close()
		if bytes.Contains(content, []byte(secret)) {
			t.Fatalf("raw content leaked in %s", entry.Name)
		}
		if strings.Contains(entry.Name, "comments") || strings.Contains(entry.Name, "externalLinks") {
			t.Fatalf("source object carried: %s", entry.Name)
		}
	}
	clean := output(t, r)
	if len(clean.GetSheetList()) != 1 {
		t.Fatal("hidden sheet exported without selection")
	}
}

func TestForeignKeyErrorsAndDuplicatePrimaryKeys(t *testing.T) {
	t.Run("orphan", func(t *testing.T) {
		b, c := demoForTest(t)
		b.Sheets[1].Data[0][1].Raw = "99999"
		mustFail(t, b, c, "订单!B2：找不到对应主键")
	})
	t.Run("duplicate", func(t *testing.T) {
		b, c := demoForTest(t)
		b.Sheets[0].Data[1][0] = b.Sheets[0].Data[0][0]
		mustFail(t, b, c, "客户!A3：主键不唯一，与 客户!A2 重复")
	})
	t.Run("excluded target", func(t *testing.T) {
		b, c := demoForTest(t)
		c.Sheets = []string{"订单"}
		mustFail(t, b, c, "关联目标必须")
	})
	t.Run("numeric IDs", func(t *testing.T) {
		b, c := demoForTest(t)
		update(&c, "客户!A", func(r *Rule) { r.NumericID = true })
		r, e := Generate(b, c)
		if e != nil {
			t.Fatal(e)
		}
		f := output(t, r)
		typ, _ := f.GetCellType("客户", "A2")
		if typ != excelize.CellTypeNumber && typ != excelize.CellTypeUnset {
			t.Fatal("numeric ID stored as text")
		}
		a, _ := f.GetCellValue("客户", "A2")
		x, _ := f.GetCellValue("订单", "B2")
		if a != x {
			t.Fatal("numeric ID mapping failed")
		}
	})
}

func TestDateCycleAndNullDependencies(t *testing.T) {
	t.Run("cycle", func(t *testing.T) {
		b, c := demoForTest(t)
		update(&c, "订单!F", func(r *Rule) { r.Kind = "after"; r.Reference = "订单!G"; r.Min = 0; r.Max = 2 })
		mustFail(t, b, c, "循环依赖")
	})
	t.Run("null date", func(t *testing.T) {
		b, c := demoForTest(t)
		b.Sheets[1].Data[0][5] = Cell{Kind: "blank"}
		mustFail(t, b, c, "订单!G2：基准日期 订单!F2 为空")
	})
}

func TestUnreviewedConfigurationCannotExport(t *testing.T) {
	b, c := demoForTest(t)
	c.Reviewed = false
	mustFail(t, b, c, "请先确认")
	c.Reviewed = true
	update(&c, "客户!B", func(r *Rule) { r.Confirmed = false })
	mustFail(t, b, c, "请配置并确认")
}

func TestFormulaValidationRejectsExternalAndUnsafeFunctions(t *testing.T) {
	for _, expr := range []string{`HYPERLINK("https://example.invalid",1)`, `WEBSERVICE("https://example.invalid")`, `[other.xlsx]Sheet1!A2`, `{ZZZ}*2`, `{C}/0`, `'未导出表'!A2`} {
		t.Run(expr, func(t *testing.T) {
			b, c := demoForTest(t)
			update(&c, "订单!E", func(r *Rule) { r.Expression = expr })
			if _, e := Generate(b, c); e == nil {
				t.Fatalf("accepted invalid formula %s", expr)
			}
		})
	}
}

func TestSourceFormulaAndFlattenedExport(t *testing.T) {
	b, c := demoForTest(t)
	update(&c, "订单!E", func(r *Rule) { r.Kind = "source_formula" })
	c.KeepFormulas = false
	r, e := Generate(b, c)
	if e != nil {
		t.Fatal(e)
	}
	f := output(t, r)
	formula, _ := f.GetCellFormula("订单", "E2")
	if formula != "" {
		t.Fatal("flattened output still has formula")
	}
	value, _ := f.GetCellValue("订单", "E2")
	if value == "" {
		t.Fatal("flattened output lost result")
	}
	b.Sheets[1].Data[0][4].Formula = `IF(C2>0,"真实常量","")`
	mustFail(t, b, c, "文本常量")
}

func TestCustomTextFormulaHasValidStringCache(t *testing.T) {
	b, c := demoForTest(t)
	update(&c, "订单!E", func(r *Rule) { r.Expression = `IF({C}>0,"测试完成","测试未完成")` })
	r, e := Generate(b, c)
	if e != nil {
		t.Fatal(e)
	}
	f := output(t, r)
	value, _ := f.GetCellValue("订单", "E2")
	if value != "测试完成" {
		t.Fatalf("bad string formula cache: %q", value)
	}
}

func TestBlanksAndConfigRoundtripRequireNewReview(t *testing.T) {
	b, c := demoForTest(t)
	b.Sheets[0].Data[0][1] = Cell{Kind: "blank"}
	r, e := Generate(b, c)
	if e != nil {
		t.Fatal(e)
	}
	f := output(t, r)
	v, _ := f.GetCellValue("客户", "B2")
	if v != "" {
		t.Fatal("blank pattern changed")
	}
	data, e := ConfigJSON(c)
	if e != nil {
		t.Fatal(e)
	}
	loaded, e := ReadConfig(bytes.NewReader(data))
	if e != nil {
		t.Fatal(e)
	}
	if loaded.Reviewed {
		t.Fatal("imported review should reset")
	}
	for _, r := range loaded.Rules {
		if r.Confirmed {
			t.Fatal("field confirmation should reset")
		}
	}
}

func TestDateDetectionAndNumericText(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	header := []any{"日期", "字符串编号", "数值"}
	_ = f.SetSheetRow("Sheet1", "A1", &header)
	_ = f.SetCellValue("Sheet1", "A2", time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC))
	_ = f.SetCellStr("Sheet1", "B2", "00123")
	_ = f.SetCellValue("Sheet1", "C2", 12.5)
	buf, _ := f.WriteToBuffer()
	b, e := Inspect(buf.Bytes(), "test.xlsx", 1)
	if e != nil {
		t.Fatal(e)
	}
	cs := b.Sheets[0].Columns
	if cs[0].Type != "date" || cs[1].Type != "text" || cs[2].Type != "number" {
		t.Fatalf("wrong inferred types: %v %v %v", cs[0].Type, cs[1].Type, cs[2].Type)
	}
}

func TestMergedRangesSurviveGeneration(t *testing.T) {
	const name = "问题清单【旧】"
	f := excelize.NewFile()
	defer f.Close()
	if err := f.SetSheetName("Sheet1", name); err != nil {
		t.Fatal(err)
	}
	for axis, value := range map[string]any{
		"A1": "问题清单", "A2": "编号", "C2": "数量", "D2": "合计",
		"A3": "原编号", "B3": "待处理", "C4": 2,
	} {
		if err := f.SetCellValue(name, axis, value); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.SetCellFormula(name, "D3", "SUM(C3:C4)"); err != nil {
		t.Fatal(err)
	}
	ranges := [][2]string{{"A1", "E1"}, {"A2", "B2"}, {"A3", "A12"}, {"B3", "C3"}, {"D3", "E12"}, {"B12", "C12"}}
	for _, span := range ranges {
		if err := f.MergeCell(name, span[0], span[1]); err != nil {
			t.Fatal(err)
		}
	}
	buf, err := f.WriteToBuffer()
	if err != nil {
		t.Fatal(err)
	}
	b, err := Inspect(buf.Bytes(), "test.xlsx", 2)
	if err != nil {
		t.Fatal(err)
	}
	s := b.Sheets[0]
	if s.Rows != 10 || len(s.Columns) != 5 || !s.Columns[4].Covered || s.Columns[2].Covered || s.Columns[3].FormulaCount != 1 {
		t.Fatalf("unexpected dimensions or column metadata: %d rows, %+v", s.Rows, s.Columns)
	}
	c := b.DefaultConfig()
	c.Reviewed = true
	c.PreserveBlanks = false
	update(&c, name+"!A", func(r *Rule) { r.Kind, r.Confirmed = "id", true })
	update(&c, name+"!B", func(r *Rule) { r.Kind, r.Confirmed = "keep", true })
	update(&c, name+"!C", func(r *Rule) { r.Kind, r.Confirmed, r.Min, r.Max = "number", true, 2, 2 })
	update(&c, name+"!D", func(r *Rule) { r.Kind, r.Confirmed = "source_formula", true })
	if err := ValidateRule(b, c, Rule{Key: name + "!E", Kind: "keep"}); err == nil {
		t.Fatal("fully covered column accepted a rule")
	}
	r, err := Generate(b, c)
	if err != nil {
		t.Fatal(err)
	}
	p := r.Preview[0]
	if len(p.Rows) != 8 || len(p.Merges) != 4 || p.Merges[1].RowSpan != 8 || p.Merges[3].ColSpan != 2 || p.Merges[3].RowSpan != 8 {
		t.Fatalf("unexpected preview layout: %+v", p)
	}
	if r.FormulaCount != 1 || p.Rows[0][0] == "原编号" || p.Rows[0][1] != "待处理" ||
		p.Rows[0][2] != nil || p.Rows[0][3] != float64(2) || p.Rows[1][0] != nil || p.Rows[1][3] != nil {
		t.Fatalf("unexpected preview values: %v", p.Rows[:2])
	}
	out := output(t, r)
	merges, err := out.GetMergeCells(name, true)
	// The title above the configured header is outside the exported area.
	if err != nil || len(merges) != len(ranges)-1 {
		t.Fatalf("unexpected exported merges: %v (%v)", merges, err)
	}
	for i, m := range merges {
		if got := [2]string{m.GetStartAxis(), m.GetEndAxis()}; got != ranges[i+1] {
			t.Errorf("merge %d: got %v, want %v", i, got, ranges[i+1])
		}
	}
	if value, err := out.GetCellValue(name, "D3"); err != nil || value != "2" {
		t.Errorf("formula cache: got %q (%v)", value, err)
	}
	if formula, err := out.GetCellFormula(name, "D3"); err != nil || formula != "SUM(C3:C4)" {
		t.Errorf("formula: got %q (%v)", formula, err)
	}
	for _, m := range merges {
		if err := out.UnmergeCell(name, m.GetStartAxis(), m.GetEndAxis()); err != nil {
			t.Fatal(err)
		}
	}
	for _, axis := range []string{"B2", "A4", "C3", "D4", "E12", "C12"} {
		if got, err := out.GetCellValue(name, axis); err != nil || got != "" {
			t.Errorf("%s should be physically empty, got %q (%v)", axis, got, err)
		}
	}
}

func TestMergeAcrossHeaderAndInvalidInputAreRejected(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	_ = f.SetCellStr("Sheet1", "A1", "字段")
	_ = f.MergeCell("Sheet1", "A1", "B2")
	buf, _ := f.WriteToBuffer()
	if _, e := Inspect(buf.Bytes(), "test.xlsx", 1); e == nil || !strings.Contains(e.Error(), "A1:B2 跨过第 1 行表头") {
		t.Fatalf("expected merge coordinates and header row, got %v", e)
	}
	if _, e := Inspect([]byte("invalid"), "test.xlsx", 1); e == nil {
		t.Fatal("invalid ZIP accepted")
	}
}

func TestHeaderFormulaReportsSourceCell(t *testing.T) {
	for _, tc := range []struct {
		axis  string
		merge bool
		want  string
	}{
		{"D3", false, "备忘录!D3 的表头含公式"},
		{"D2", true, "备忘录!D2 含公式，其合并区域覆盖了第 3 行表头"},
	} {
		t.Run(tc.axis, func(t *testing.T) {
			f := excelize.NewFile()
			defer f.Close()
			const name = "备忘录"
			if err := f.SetSheetName("Sheet1", name); err != nil {
				t.Fatal(err)
			}
			if err := f.SetCellFormula(name, tc.axis, `="备注"`); err != nil {
				t.Fatal(err)
			}
			if err := f.SetCellStr(name, "A3", "普通字段"); err != nil {
				t.Fatal(err)
			}
			if tc.merge {
				if err := f.MergeCell(name, tc.axis, "D3"); err != nil {
					t.Fatal(err)
				}
				if err := f.MergeCell(name, "D4", "E4"); err != nil {
					t.Fatal(err)
				}
			} else if err := f.SetCellStr(name, "D4", "演示值"); err != nil {
				t.Fatal(err)
			}
			buf, err := f.WriteToBuffer()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := Inspect(buf.Bytes(), "test.xlsx", 3); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestRuleValidationReportsColumnAndSourceFormulaCell(t *testing.T) {
	b, c := demoForTest(t)
	b.Sheets[1].Data[3][4].Formula = `"自定义文本"`
	update(&c, "订单!E", func(r *Rule) { r.Kind = "source_formula" })
	mustFail(t, b, c, "订单!E5：原公式含文本常量")
	draft := Rule{Key: "订单!H", Kind: "enum", ValueType: "bool", Values: []string{"true", "invalid"}}
	if err := ValidateRule(b, c, draft); err == nil || !strings.Contains(err.Error(), "订单!H 列「订单状态」：枚举取值第 2 项无效") {
		t.Fatalf("expected enum column and item location, got %v", err)
	}
}

func TestFormulaCyclesAndUnboundedRangesAreRejected(t *testing.T) {
	for _, expr := range []string{"{E}+1", "SUM(C:C)", "SUM(A1:XFD1048576)", "A999999"} {
		t.Run(expr, func(t *testing.T) {
			b, c := demoForTest(t)
			update(&c, "订单!E", func(r *Rule) { r.Expression = expr })
			if _, e := Generate(b, c); e == nil {
				t.Fatalf("accepted cyclic or unbounded formula: %s", expr)
			}
		})
	}
}

func TestTypedEnumsAndCrossSheetFormulas(t *testing.T) {
	b, c := demoForTest(t)
	update(&c, "订单!H", func(r *Rule) { r.ValueType = "number"; r.Values = []string{"0", "1", "2"} })
	r, e := Generate(b, c)
	if e != nil {
		t.Fatal(e)
	}
	f := output(t, r)
	v, _ := f.GetCellValue("订单", "H2", excelize.Options{RawCellValue: true})
	if v != "0" {
		t.Fatalf("unexpected numeric enum %s", v)
	}
	typ, _ := f.GetCellType("订单", "H2")
	if typ != excelize.CellTypeNumber && typ != excelize.CellTypeUnset {
		t.Fatal("numeric enum written as text")
	}
	update(&c, "订单!E", func(r *Rule) { r.Expression = "COUNTA('客户'!A2:A4)+{C}" })
	if _, e = Generate(b, c); e != nil {
		t.Fatalf("valid cross-sheet formula rejected: %v", e)
	}
}

func TestSampleRuleAndDistinctCount(t *testing.T) {
	b, c := demoForTest(t)
	if got := b.Sheets[1].Columns[7].Distinct; got != 1 {
		t.Errorf("status distinct count: got %d, want 1", got)
	}
	if got := b.Sheets[1].Columns[0].Distinct; got != 8 {
		t.Errorf("order id distinct count: got %d, want 8", got)
	}
	samples, err := SampleRule(b, c, Rule{Key: "订单!H", Kind: "enum", ValueType: "text", Values: []string{"甲", "乙"}})
	if err != nil || strings.Join(samples, ",") != "甲,乙,甲" {
		t.Errorf("enum samples: got %v (%v)", samples, err)
	}
	samples, err = SampleRule(b, c, Rule{Key: "客户!B", Kind: "name"})
	if err != nil || len(samples) != 3 || samples[0] != "测试人员000001" {
		t.Errorf("name samples: got %v (%v)", samples, err)
	}
	samples, err = SampleRule(b, c, Rule{Key: "订单!B", Kind: "foreign", Reference: "客户!A"})
	if err != nil || len(samples) != 0 {
		t.Errorf("dependent rules should not be sampled: got %v (%v)", samples, err)
	}
	if _, err = SampleRule(b, c, Rule{Key: "订单!C", Kind: "number", Min: 5, Max: 1}); err == nil || !strings.Contains(err.Error(), "最小值不能大于最大值") {
		t.Errorf("expected range validation, got %v", err)
	}
	b.Sheets[0].Data[1][0] = b.Sheets[0].Data[0][0]
	if _, err = SampleRule(b, c, Rule{Key: "客户!A", Kind: "id", Prefix: "CUS"}); err == nil || !strings.Contains(err.Error(), "主键不唯一") {
		t.Errorf("expected duplicate key error, got %v", err)
	}
}
