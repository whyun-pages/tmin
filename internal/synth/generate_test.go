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
		mustFail(t, b, c, "找不到对应主键")
	})
	t.Run("duplicate", func(t *testing.T) {
		b, c := demoForTest(t)
		b.Sheets[0].Data[1][0] = b.Sheets[0].Data[0][0]
		mustFail(t, b, c, "主键不唯一")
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
		mustFail(t, b, c, "基准日期为空")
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

func TestMergedDataAndInvalidInputAreRejected(t *testing.T) {
	f := excelize.NewFile()
	defer f.Close()
	_ = f.SetCellStr("Sheet1", "A1", "字段")
	_ = f.SetCellStr("Sheet1", "A2", "演示")
	_ = f.MergeCell("Sheet1", "A2", "B2")
	buf, _ := f.WriteToBuffer()
	if _, e := Inspect(buf.Bytes(), "test.xlsx", 1); e == nil {
		t.Fatal("merged data accepted")
	}
	if _, e := Inspect([]byte("invalid"), "test.xlsx", 1); e == nil {
		t.Fatal("invalid ZIP accepted")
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
