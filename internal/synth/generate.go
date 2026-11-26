package synth

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"
)

type PreviewSheet struct {
	Name      string       `json:"name"`
	Headers   []string     `json:"headers"`
	Rows      [][]any      `json:"rows"`
	TotalRows int          `json:"totalRows"`
	Merges    []MergeRange `json:"merges,omitempty"`
}
type Result struct {
	Preview       []PreviewSheet `json:"preview"`
	Sheets        int            `json:"sheets"`
	Cells         int            `json:"cells"`
	FormulaCount  int            `json:"formulaCount"`
	RelationCount int            `json:"relationCount"`
	Warnings      []string       `json:"warnings"`
	Bytes         []byte         `json:"-"`
	Config        Config         `json:"-"`
}

// FieldError identifies the field responsible for a generation failure.
type FieldError struct {
	Key string
	Err error
}

func (e *FieldError) Error() string { return e.Err.Error() }
func (e *FieldError) Unwrap() error { return e.Err }

type location struct {
	sheet    string
	row, col int
}

// originalNumber keeps the numeric payload without Excelize's float rounding.
type originalNumber string

type generator struct {
	book      *Book
	cfg       Config
	out       *excelize.File
	rules     map[string]Rule
	cols      map[string]Column
	sheets    map[string]*Sheet
	values    map[location]any
	states    map[location]int
	ids       map[string]map[string]any
	formulas  map[location]string
	count     int
	relations int
}

func Generate(b *Book, c Config) (*Result, error) {
	if !c.Reviewed {
		return nil, errors.New("请先确认表名、列名、行数、空值位置及业务规则可以交付")
	}
	if c.Version != 1 {
		return nil, fmt.Errorf("配置字段 version 的值 %d 不受支持", c.Version)
	}
	g, chosen, err := ruleValidator(b, c)
	if err != nil {
		return nil, err
	}
	g.out = excelize.NewFile()
	defer g.out.Close()
	g.values = map[location]any{}
	g.states = map[location]int{}
	g.ids = map[string]map[string]any{}
	g.formulas = map[location]string{}
	keepDateSystem := false
	for _, s := range b.Sheets {
		if g.sheets[s.Name] == nil {
			continue
		}
		for _, col := range s.Columns {
			if col.Covered {
				continue
			}
			r, ok := g.rules[col.Key]
			if !ok || !r.Confirmed || r.Kind == "pending" {
				return nil, columnError(col, errors.New("请配置并确认字段规则"))
			}
			if err := g.validate(col, r); err != nil {
				return nil, err
			}
			keepDateSystem = keepDateSystem || (r.Kind == "keep" && (col.Type == "date" || col.Type == "mixed"))
		}
	}
	if keepDateSystem && b.date1904 {
		if err := g.out.SetWorkbookProps(&excelize.WorkbookPropsOptions{Date1904: &b.date1904}); err != nil {
			return nil, err
		}
	}
	// A fresh workbook removes all non-allowlisted source objects and metadata.
	for i, s := range b.Sheets {
		if g.sheets[s.Name] == nil {
			continue
		}
		if len(g.out.GetSheetList()) == 1 && g.out.GetSheetList()[0] == "Sheet1" && i == firstSelected(b, chosen) {
			if err := g.out.SetSheetName("Sheet1", s.Name); err != nil {
				return nil, err
			}
		} else {
			if _, e := g.out.NewSheet(s.Name); e != nil {
				return nil, e
			}
		}
	}
	// Build primary-key maps before foreign keys; never export the real-to-fake maps.
	for _, s := range b.Sheets {
		if g.sheets[s.Name] == nil {
			continue
		}
		for _, col := range s.Columns {
			if g.rules[col.Key].Kind == "id" {
				if err := g.buildIDs(s, col, g.rules[col.Key]); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, s := range b.Sheets {
		if g.sheets[s.Name] == nil {
			continue
		}
		for _, col := range s.Columns {
			if len(s.headerCovered) > col.Index && s.headerCovered[col.Index] {
				continue
			}
			axis, _ := excelize.CoordinatesToCellName(col.Index+1, b.HeaderRow)
			if e := g.out.SetCellStr(s.Name, axis, col.Name); e != nil {
				return nil, e
			}
		}
	}
	for _, s := range b.Sheets {
		if g.sheets[s.Name] == nil {
			continue
		}
		for i := 0; i < s.Rows; i++ {
			for j := range s.Columns {
				if _, e := g.value(location{s.Name, i, j}); e != nil {
					return nil, e
				}
			}
		}
	}
	if e := g.validateFormulaGraph(); e != nil {
		return nil, e
	}
	for loc, v := range g.values {
		axis, _ := excelize.CoordinatesToCellName(loc.col+1, loc.row+b.HeaderRow+1)
		if v == nil {
			continue
		}
		if f, ok := g.formulas[loc]; ok {
			if e := g.out.SetCellFormula(loc.sheet, axis, f); e != nil {
				return nil, e
			}
		} else if raw, ok := v.(originalNumber); ok {
			if e := g.out.SetCellDefault(loc.sheet, axis, string(raw)); e != nil {
				return nil, e
			}
		} else if e := g.out.SetCellValue(loc.sheet, axis, v); e != nil {
			return nil, e
		}
	}
	// Recalculate strictly against the generated workbook, never against source caches.
	caches := map[string]map[string]string{}
	locs := make([]location, 0, len(g.formulas))
	for loc := range g.formulas {
		locs = append(locs, loc)
	}
	sort.Slice(locs, func(i, j int) bool {
		a, b := locs[i], locs[j]
		if a.sheet != b.sheet {
			return a.sheet < b.sheet
		}
		if a.row != b.row {
			return a.row < b.row
		}
		return a.col < b.col
	})
	for _, loc := range locs {
		axis, _ := excelize.CoordinatesToCellName(loc.col+1, loc.row+b.HeaderRow+1)
		value, e := g.out.CalcCellValue(loc.sheet, axis, excelize.Options{RawCellValue: true, MaxCalcIterations: 1000})
		if e != nil || strings.HasPrefix(value, "#") {
			return nil, g.fieldError(loc, errors.New("公式无法通过校验，请检查引用、循环或不支持的函数"))
		}
		if caches[loc.sheet] == nil {
			caches[loc.sheet] = map[string]string{}
		}
		caches[loc.sheet][axis] = value
		var typed any = value
		if n, e := strconv.ParseFloat(value, 64); e == nil {
			if math.IsInf(n, 0) || math.IsNaN(n) {
				return nil, g.fieldError(loc, errors.New("公式结果超出有效范围"))
			}
			typed = n
		} else if value == "TRUE" {
			typed = true
		} else if value == "FALSE" {
			typed = false
		}
		g.values[loc] = typed
	}
	if !c.KeepFormulas {
		for loc := range g.formulas {
			axis, _ := excelize.CoordinatesToCellName(loc.col+1, loc.row+b.HeaderRow+1)
			if e := g.out.SetCellFormula(loc.sheet, axis, ""); e != nil {
				return nil, e
			}
			if e := g.out.SetCellValue(loc.sheet, axis, g.values[loc]); e != nil {
				return nil, e
			}
		}
	}
	res := &Result{Preview: []PreviewSheet{}, Sheets: len(g.sheets), Cells: g.count, FormulaCount: len(g.formulas), RelationCount: g.relations, Warnings: append([]string{}, b.Warnings...), Config: c}
	for _, s := range b.Sheets {
		if g.sheets[s.Name] == nil {
			continue
		}
		if e := g.style(s); e != nil {
			return nil, e
		}
		// Add merges after calculation so covered coordinates stay blank in formulas.
		p := PreviewSheet{Name: s.Name, TotalRows: s.Rows, Headers: []string{}, Rows: [][]any{}}
		previewRows := min(s.Rows, 8)
		for _, m := range s.Merges {
			start, _ := excelize.CoordinatesToCellName(m.Column+1, b.HeaderRow+1+m.Row)
			end, _ := excelize.CoordinatesToCellName(m.Column+m.ColSpan, b.HeaderRow+m.Row+m.RowSpan)
			if err := g.out.MergeCell(s.Name, start, end); err != nil {
				return nil, fmt.Errorf("工作表 %s 无法恢复合并区域 %s:%s：%w", s.Name, start, end, err)
			}
			if m.Row < previewRows {
				m.RowSpan = min(m.RowSpan, previewRows-m.Row)
				p.Merges = append(p.Merges, m)
			}
		}
		for _, col := range s.Columns {
			p.Headers = append(p.Headers, col.Name)
		}
		for i := 0; i < previewRows; i++ {
			row := []any{}
			for j := range s.Columns {
				v := g.values[location{s.Name, i, j}]
				switch t := v.(type) {
				case time.Time:
					v = t.Format("2006-01-02 15:04:05")
				case originalNumber:
					v = string(t)
					if s.Data[i][j].Kind == "date" {
						serial, _ := strconv.ParseFloat(string(t), 64)
						if serial <= 2958465 {
							if date, err := excelize.ExcelDateToTime(serial, b.date1904); err == nil {
								v = date.Format("2006-01-02 15:04:05")
							}
						}
					}
				}
				row = append(row, v)
			}
			p.Rows = append(p.Rows, row)
		}
		res.Preview = append(res.Preview, p)
	}
	buf, e := g.out.WriteToBuffer()
	if e != nil {
		return nil, e
	}
	res.Bytes = buf.Bytes()
	if c.KeepFormulas && len(g.formulas) > 0 {
		res.Bytes, e = patchCaches(res.Bytes, g.out.GetSheetList(), caches)
		if e != nil {
			return nil, e
		}
	}
	return res, nil
}

func firstSelected(b *Book, c map[string]bool) int {
	for i, s := range b.Sheets {
		if c[s.Name] {
			return i
		}
	}
	return -1
}

// ValidateRule checks a draft using the same rule validation as Generate.
// Unselected sheets may still be configured for later use.
func ValidateRule(b *Book, c Config, draft Rule) error {
	selected := append([]string(nil), c.Sheets...)
	for _, sheet := range b.Sheets {
		for _, col := range sheet.Columns {
			if col.Key != draft.Key {
				continue
			}
			included := false
			for _, name := range selected {
				included = included || name == sheet.Name
			}
			if !included {
				selected = append(selected, sheet.Name)
			}
			c.Sheets = selected
			g, _, err := ruleValidator(b, c)
			if err != nil {
				return err
			}
			return g.validate(col, draft)
		}
	}
	return fmt.Errorf("字段 %q 不属于当前工作簿", draft.Key)
}

// SampleRule generates up to three example values for a draft whose values do
// not depend on other fields. Dependent rules return no samples.
func SampleRule(b *Book, c Config, draft Rule) ([]string, error) {
	switch draft.Kind {
	case "text", "name", "address", "phone", "email", "bool", "number", "enum", "date", "typed", "id":
	default:
		return []string{}, nil
	}
	if err := ValidateRule(b, c, draft); err != nil {
		return nil, err
	}
	for i := range b.Sheets {
		s := &b.Sheets[i]
		for _, col := range s.Columns {
			if col.Key != draft.Key {
				continue
			}
			g := &generator{book: b, cfg: c, rules: map[string]Rule{col.Key: draft}, cols: map[string]Column{col.Key: col}, sheets: map[string]*Sheet{s.Name: s}, values: map[location]any{}, states: map[location]int{}, ids: map[string]map[string]any{}, formulas: map[location]string{}}
			if draft.Kind == "id" {
				if err := g.buildIDs(*s, col, draft); err != nil {
					return nil, err
				}
			}
			samples := []string{}
			for row := 0; row < len(s.Data) && len(samples) < 3; row++ {
				if cell := s.Data[row][col.Index]; cell.Covered || cell.Kind == "blank" {
					continue
				}
				v, err := g.value(location{s.Name, row, col.Index})
				if err != nil {
					return nil, err
				}
				if v != nil {
					samples = append(samples, sampleText(v))
				}
			}
			return samples, nil
		}
	}
	return nil, fmt.Errorf("字段 %q 不属于当前工作簿", draft.Key)
}

func sampleText(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.Format("2006-01-02")
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "TRUE"
		}
		return "FALSE"
	default:
		return fmt.Sprint(t)
	}
}

func ruleValidator(b *Book, c Config) (*generator, map[string]bool, error) {
	g := &generator{book: b, cfg: c, rules: map[string]Rule{}, cols: map[string]Column{}, sheets: map[string]*Sheet{}}
	chosen := map[string]bool{}
	for _, n := range c.Sheets {
		if chosen[n] {
			return nil, nil, fmt.Errorf("工作表 %q 选择重复", n)
		}
		chosen[n] = true
	}
	for i := range b.Sheets {
		s := &b.Sheets[i]
		if chosen[s.Name] {
			g.sheets[s.Name] = s
			for _, col := range s.Columns {
				if !col.Covered {
					g.cols[col.Key] = col
				}
			}
		}
	}
	if len(chosen) == 0 {
		return nil, nil, errors.New("请选择有效的工作表")
	}
	for _, name := range c.Sheets {
		if g.sheets[name] == nil {
			return nil, nil, fmt.Errorf("当前工作簿中没有选中的工作表 %q", name)
		}
	}
	for _, r := range c.Rules {
		if col, ok := g.cols[r.Key]; ok {
			if _, exists := g.rules[r.Key]; exists {
				return nil, nil, columnError(col, errors.New("字段规则重复"))
			}
			g.rules[r.Key] = r
		}
	}
	return g, chosen, nil
}

func (g *generator) validate(c Column, r Rule) error {
	err := g.validateRule(c, r)
	var located *FieldError
	if err == nil || errors.As(err, &located) {
		return err
	}
	return columnError(c, err)
}

func columnError(c Column, err error) *FieldError {
	return &FieldError{Key: c.Key, Err: fmt.Errorf("%s!%s 列「%s」：%w", c.Sheet, c.Letter, c.Name, err)}
}

func (g *generator) firstFormulaError(c Column, err error) error {
	for i, row := range g.sheets[c.Sheet].Data {
		if row[c.Index].Formula != "" {
			return g.fieldError(location{c.Sheet, i, c.Index}, err)
		}
	}
	return err
}

func (g *generator) validateRule(c Column, r Rule) error {
	if c.Covered {
		return errors.New("该列的数据单元格均被合并区域覆盖，无需配置字段规则")
	}
	switch r.Kind {
	case "pending":
		return errors.New("请先选择替换方式")
	case "text", "name", "address", "phone", "email", "bool", "blank", "typed":
	case "keep":
		if c.FormulaCount > 0 {
			return g.firstFormulaError(c, errors.New("该列含有公式，请选择自定义计算公式或保留并重算原公式"))
		}
	case "number":
		if math.IsNaN(r.Min) || math.Abs(r.Min) > 1e12 {
			return errors.New("最小值必须是绝对值不超过 10^12 的数值")
		}
		if math.IsNaN(r.Max) || math.Abs(r.Max) > 1e12 {
			return errors.New("最大值必须是绝对值不超过 10^12 的数值")
		}
		if r.Min > r.Max {
			return errors.New("最小值不能大于最大值")
		}
		if r.Decimals < 0 || r.Decimals > 6 {
			return errors.New("小数位必须在 0 到 6 之间")
		}
		factor := math.Pow10(r.Decimals)
		if math.Ceil(r.Min*factor) > math.Floor(r.Max*factor) {
			return errors.New("指定区间没有符合小数位要求的数值")
		}
	case "enum":
		if len(r.Values) == 0 {
			return errors.New("请手动填写枚举取值，每行一个")
		}
		for i, v := range r.Values {
			if v == "" {
				return fmt.Errorf("枚举取值第 %d 项不能为空", i+1)
			}
			if _, e := enumValue(v, r.ValueType); e != nil {
				return fmt.Errorf("枚举取值第 %d 项无效：%w", i+1, e)
			}
		}
	case "id":
		if c.FormulaCount > 0 {
			return g.firstFormulaError(c, errors.New("主键不能来自原公式，请改为普通值后导入"))
		}
	case "foreign":
		t, ok := g.cols[r.Reference]
		if !ok || g.rules[r.Reference].Kind != "id" {
			return errors.New("关联目标必须是已选择工作表中的主键字段")
		}
		if t.Key == c.Key {
			return errors.New("关联目标不能是自己")
		}
		if c.FormulaCount > 0 {
			return g.firstFormulaError(c, errors.New("关联字段不能来自原公式"))
		}
	case "date":
		a, e := time.Parse("2006-01-02", r.Start)
		if e != nil {
			return errors.New("开始日期格式应为 YYYY-MM-DD")
		}
		b, e := time.Parse("2006-01-02", r.End)
		if e != nil || b.Before(a) || b.Sub(a).Hours() > 24*365*100 {
			return errors.New("结束日期无效，日期范围不能超过 100 年")
		}
	case "after":
		t, ok := g.cols[r.Reference]
		if !ok || t.Sheet != c.Sheet || t.Key == c.Key {
			return errors.New("请选择同一工作表中的其他日期字段")
		}
		k := g.rules[t.Key].Kind
		if k != "date" && k != "after" {
			return errors.New("基准列必须采用日期或后置日期规则")
		}
		if r.Min < 0 || r.Max < r.Min || r.Max > 36500 || math.Trunc(r.Min) != r.Min || math.Trunc(r.Max) != r.Max {
			return errors.New("日期间隔必须为 0 到 36500 之间的整数天")
		}
	case "formula":
		if strings.TrimSpace(r.Expression) == "" {
			return errors.New("请填写新的公式，使用 {列字母} 引用同一行，例如 ROUND({C}*{D},2)")
		}
		if _, e := g.formula(c.Sheet, 0, r.Expression, true); e != nil {
			return e
		}
	case "source_formula":
		if c.FormulaCount == 0 {
			return errors.New("该列没有原公式")
		}
		for i, row := range g.sheets[c.Sheet].Data {
			if row[c.Index].Formula != "" {
				if _, e := g.formula(c.Sheet, i, row[c.Index].Formula, false); e != nil {
					return g.fieldError(location{c.Sheet, i, c.Index}, e)
				}
			}
		}
	default:
		return errors.New("未知或尚未配置的替换规则")
	}
	if len([]rune(r.Prefix)) > 80 {
		return errors.New("测试前缀不能超过 80 个字符")
	}
	return nil
}

func canonical(c Cell) string {
	if c.Kind == "number" {
		if n, e := strconv.ParseFloat(c.Raw, 64); e == nil {
			return "n:" + strconv.FormatFloat(n, 'g', -1, 64)
		}
	}
	return "s:" + c.Raw
}

func randomInt(max int64) int64 {
	if max <= 1 {
		return 0
	}
	n, e := rand.Int(rand.Reader, big.NewInt(max))
	if e != nil {
		panic("操作系统随机数不可用")
	}
	return n.Int64()
}
func nonce() string {
	var b [8]byte
	if _, e := rand.Read(b[:]); e != nil {
		panic("操作系统随机数不可用")
	}
	return fmt.Sprintf("%x", binary.LittleEndian.Uint64(b[:]))[:8]
}

func (g *generator) buildIDs(s Sheet, c Column, r Rule) error {
	m := map[string]any{}
	g.ids[c.Key] = m
	sourceRows := map[string]int{}
	for i, row := range s.Data {
		v := row[c.Index]
		if v.Kind != "blank" {
			key := canonical(v)
			if first := sourceRows[key]; first != 0 {
				firstAxis := c.Letter + strconv.Itoa(g.book.HeaderRow+first)
				return g.fieldError(location{s.Name, i, c.Index}, fmt.Errorf("主键不唯一，与 %s!%s 重复，请改用其他主键或一致替换规则", s.Name, firstAxis))
			}
			sourceRows[key] = i + 1
		}
	}
	prefix := r.Prefix
	if prefix == "" {
		prefix = "TEST"
	}
	prefix += "_" + nonce() + "_"
	start := int64(800000000000) + randomInt(100000000000)
	for i, row := range s.Data {
		v := row[c.Index]
		if v.Kind == "blank" {
			continue
		}
		k := canonical(v)
		var value any
		if r.NumericID {
			for sourceRows["n:"+strconv.FormatInt(start, 10)] != 0 {
				start++
			}
			value = start
			start++
		} else {
			value = fmt.Sprintf("%s%06d", prefix, i+1)
			for sourceRows["s:"+value.(string)] != 0 {
				value = prefix + nonce()
			}
		}
		m[k] = value
	}
	return nil
}

func (g *generator) fieldError(loc location, err error) error {
	col := g.sheets[loc.sheet].Columns[loc.col]
	axis := col.Letter + strconv.Itoa(g.book.HeaderRow+loc.row+1)
	return &FieldError{Key: col.Key, Err: fmt.Errorf("%s!%s：%w", loc.sheet, axis, err)}
}

func (g *generator) value(loc location) (any, error) {
	value, err := g.generateValue(loc)
	var fieldError *FieldError
	if err != nil && !errors.As(err, &fieldError) {
		err = g.fieldError(loc, err)
	}
	return value, err
}

func (g *generator) generateValue(loc location) (any, error) {
	if g.states[loc] == 2 {
		return g.values[loc], nil
	}
	if g.states[loc] == 1 {
		return nil, errors.New("存在循环依赖")
	}
	g.states[loc] = 1
	s := g.sheets[loc.sheet]
	col := s.Columns[loc.col]
	rule := g.rules[col.Key]
	src := s.Data[loc.row][loc.col]
	var v any
	var e error
	if src.Covered || (src.Kind == "blank" && (g.cfg.PreserveBlanks || rule.Kind == "keep")) {
		g.states[loc] = 2
		g.values[loc] = nil
		return nil, nil
	}
	i := loc.row + 1
	prefix := rule.Prefix
	if prefix == "" {
		prefix = "测试"
	}
	switch rule.Kind {
	case "text":
		v = fmt.Sprintf("%s_%s_%06d", prefix, col.Letter, i)
	case "name":
		v = fmt.Sprintf("测试人员%06d", i)
	case "address":
		v = fmt.Sprintf("测试市测试区测试路%d号测试楼%d室", i, (i%99)+1)
	case "phone":
		v = fmt.Sprintf("000%08d", i) // Deliberately non-dialable test prefix.
	case "email":
		v = fmt.Sprintf("test%06d@example.invalid", i)
	case "bool":
		v = randomInt(2) == 1
	case "blank":
		v = nil
	case "keep":
		v, e = originalValue(src)
	case "typed":
		switch src.Kind {
		case "number":
			v = float64(randomInt(100000)+1) / 100
		case "bool":
			v = randomInt(2) == 1
		case "date":
			base := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
			v = base.AddDate(0, 0, int(randomInt(365)))
		default:
			v = fmt.Sprintf("测试_%s_%06d", col.Letter, i)
		}
	case "number":
		factor := math.Pow10(rule.Decimals)
		lo := math.Ceil(rule.Min * factor)
		hi := math.Floor(rule.Max * factor)
		if hi-lo > float64(math.MaxInt64-1) {
			return nil, errors.New("数值生成范围过大")
		}
		v = (lo + float64(randomInt(int64(hi-lo)+1))) / factor
	case "enum":
		v, e = enumValue(rule.Values[(i-1)%len(rule.Values)], rule.ValueType)
	case "id":
		if src.Kind == "blank" {
			if rule.NumericID {
				v = int64(900000000000) + int64(i)
			} else {
				v = prefix + "_EMPTY_" + nonce()
			}
		} else {
			v = g.ids[col.Key][canonical(src)]
		}
	case "foreign":
		if src.Kind == "blank" {
			return nil, errors.New("关联字段为空，请保留空值或补全原数据")
		}
		var ok bool
		v, ok = g.ids[rule.Reference][canonical(src)]
		if !ok {
			return nil, errors.New("找不到对应主键，请检查字段类型、目标和原始关联")
		}
		g.relations++
	case "date":
		start, _ := time.Parse("2006-01-02", rule.Start)
		end, _ := time.Parse("2006-01-02", rule.End)
		v = start.AddDate(0, 0, int(randomInt(int64(end.Sub(start).Hours()/24)+1)))
	case "after":
		ref := g.cols[rule.Reference]
		base, e2 := g.value(location{loc.sheet, loc.row, ref.Index})
		if e2 != nil {
			return nil, e2
		}
		t, ok := base.(time.Time)
		if !ok {
			axis := ref.Letter + strconv.Itoa(i+g.book.HeaderRow)
			return nil, fmt.Errorf("基准日期 %s!%s 为空或不是日期", ref.Sheet, axis)
		}
		days := int(rule.Min) + int(randomInt(int64(rule.Max-rule.Min)+1))
		v = t.AddDate(0, 0, days)
	case "formula":
		var f string
		f, e = g.formula(loc.sheet, loc.row, rule.Expression, true)
		if e == nil {
			g.formulas[loc] = f
			v = float64(0)
		}
	case "source_formula":
		if src.Formula == "" {
			v = fmt.Sprintf("测试_%s_%06d", col.Letter, i)
			switch src.Kind {
			case "number":
				v = float64(randomInt(1000) + 1)
			case "date":
				v = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC).AddDate(0, 0, i)
			case "bool":
				v = randomInt(2) == 1
			}
		} else {
			var f string
			f, e = g.formula(loc.sheet, loc.row, src.Formula, false)
			if e == nil {
				g.formulas[loc] = f
				v = float64(0)
			}
		}
	default:
		e = errors.New("替换规则未配置")
	}
	if e != nil {
		return nil, e
	}
	g.values[loc] = v
	g.states[loc] = 2
	g.count++
	return v, nil
}

func originalValue(src Cell) (any, error) {
	switch src.Kind {
	case "number":
		return originalNumber(src.Raw), nil
	case "bool":
		value, err := strconv.ParseBool(src.Raw)
		if err != nil {
			return nil, errors.New("原布尔值无效")
		}
		return value, nil
	case "date":
		if serial, err := strconv.ParseFloat(src.Raw, 64); err == nil && !math.IsNaN(serial) && !math.IsInf(serial, 0) {
			return originalNumber(src.Raw), nil
		}
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05Z", "20060102T150405Z", "20060102T150405", time.DateOnly} {
			if value, err := time.Parse(layout, src.Raw); err == nil {
				return value, nil
			}
		}
		return nil, errors.New("原日期值无法读取")
	default:
		return src.Raw, nil
	}
}

var placeholder = regexp.MustCompile(`\{([A-Za-z]{1,3})\}`)
var functions = regexp.MustCompile(`(?i)([a-z_][a-z0-9_.]*)\s*\(`)
var sheetReference = regexp.MustCompile(`(?:'((?:[^']|'')+)'|([\p{L}\p{N}_]+))!`)
var allowedFunctions = map[string]bool{"SUM": true, "ROUND": true, "ROUNDUP": true, "ROUNDDOWN": true, "IF": true, "IFERROR": true, "MIN": true, "MAX": true, "ABS": true, "COUNT": true, "COUNTA": true, "AVERAGE": true, "AND": true, "OR": true, "NOT": true, "DATE": true, "YEAR": true, "MONTH": true, "DAY": true, "SUMIF": true, "SUMIFS": true, "COUNTIF": true, "COUNTIFS": true, "VLOOKUP": true, "INDEX": true, "MATCH": true, "MOD": true, "INT": true}

func (g *generator) formula(sheet string, row int, formula string, custom bool) (string, error) {
	f := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(formula), "="))
	if len(f) > 4096 {
		return "", errors.New("公式超过 4096 字符")
	}
	if custom {
		var invalidColumn string
		f = placeholder.ReplaceAllStringFunc(f, func(m string) string {
			letter := strings.ToUpper(strings.Trim(m, "{}"))
			n, e := excelize.ColumnNameToNumber(letter)
			if e != nil || n > len(g.sheets[sheet].Columns) {
				invalidColumn = letter
			}
			return fmt.Sprintf("%s%d", letter, row+g.book.HeaderRow+1)
		})
		if invalidColumn != "" {
			return "", fmt.Errorf("公式中的 %s 列不存在", invalidColumn)
		}
	} else if strings.Contains(f, `"`) {
		return "", errors.New("原公式含文本常量，请改用自定义公式重新填写可交付的常量")
	}
	if strings.ContainsAny(f, "[]{}|\\\r\n;") {
		return "", errors.New("不支持外部链接、数组、结构化引用或特殊公式，请改为普通单元格公式")
	}
	// Scan quoted text separately: custom constants are explicitly supplied by the user.
	var code strings.Builder
	quoted := false
	for i := 0; i < len(f); i++ {
		if f[i] == '"' {
			if quoted && i+1 < len(f) && f[i+1] == '"' {
				i++
				continue
			}
			quoted = !quoted
			code.WriteByte(' ')
		} else if !quoted {
			code.WriteByte(f[i])
		}
	}
	if quoted {
		return "", errors.New("公式文本引号未闭合")
	}
	plain := code.String()
	for _, m := range functions.FindAllStringSubmatch(plain, -1) {
		if !allowedFunctions[strings.ToUpper(m[1])] {
			return "", fmt.Errorf("函数 %s 未在首版支持列表中，请换用普通计算公式", m[1])
		}
	}
	for _, m := range sheetReference.FindAllStringSubmatch(plain, -1) {
		sn := m[1]
		if sn != "" {
			sn = strings.ReplaceAll(sn, "''", "'")
		} else {
			sn = m[2]
		}
		if g.sheets[sn] == nil {
			return "", fmt.Errorf("公式引用了未选中的工作表 %q", sn)
		}
	}
	if strings.ContainsAny(plain, "@#") {
		return "", errors.New("不支持溢出、隐式交叉或错误引用")
	}
	if f == "" {
		return "", errors.New("公式不能为空")
	}
	return f, nil
}

func (g *generator) style(s Sheet) error {
	header, e := g.out.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true, Color: "FFFFFF", Family: "Microsoft YaHei", Size: 11}, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"1B4D5C"}}, Alignment: &excelize.Alignment{Vertical: "center", WrapText: true}})
	if e != nil {
		return e
	}
	last, _ := excelize.ColumnNumberToName(len(s.Columns))
	h := g.book.HeaderRow
	if e = g.out.SetCellStyle(s.Name, fmt.Sprintf("A%d", h), fmt.Sprintf("%s%d", last, h), header); e != nil {
		return e
	}
	if e = g.out.SetRowHeight(s.Name, h, 30); e != nil {
		return e
	}
	for _, col := range s.Columns {
		r := g.rules[col.Key]
		format := "@"
		switch r.Kind {
		case "number":
			format = "0"
			if r.Decimals > 0 {
				format += "." + strings.Repeat("0", r.Decimals)
			}
		case "date", "after":
			format = "yyyy-mm-dd"
		case "id", "foreign":
			format = "General"
		case "formula", "source_formula", "typed", "bool", "keep":
			format = "General"
		case "enum":
			if r.ValueType == "number" || r.ValueType == "bool" {
				format = "General"
			}
		}
		cellStyle := excelize.Style{CustomNumFmt: &format, Font: &excelize.Font{Family: "Microsoft YaHei", Size: 10}, Alignment: &excelize.Alignment{Vertical: "center"}}
		style, e := g.out.NewStyle(&cellStyle)
		if e != nil {
			return e
		}
		if s.Rows > 0 {
			if e = g.out.SetCellStyle(s.Name, fmt.Sprintf("%s%d", col.Letter, h+1), fmt.Sprintf("%s%d", col.Letter, h+s.Rows), style); e != nil {
				return e
			}
		}
		if r.Kind == "keep" && (col.Type == "date" || col.Type == "mixed") {
			dateFormat := "yyyy-mm-dd hh:mm:ss"
			cellStyle.CustomNumFmt = &dateFormat
			dateStyle, err := g.out.NewStyle(&cellStyle)
			if err != nil {
				return err
			}
			for i, row := range s.Data {
				if row[col.Index].Kind == "date" {
					axis, _ := excelize.CoordinatesToCellName(col.Index+1, h+i+1)
					if err := g.out.SetCellStyle(s.Name, axis, axis, dateStyle); err != nil {
						return err
					}
				}
			}
		}
		width := 20.0
		if r.Kind == "address" {
			width = 44
		}
		if e = g.out.SetColWidth(s.Name, col.Letter, col.Letter, width); e != nil {
			return e
		}
	}
	if e = g.out.SetPanes(s.Name, &excelize.Panes{Freeze: true, YSplit: h, TopLeftCell: fmt.Sprintf("A%d", h+1), ActivePane: "bottomLeft"}); e != nil {
		return e
	}
	return nil
}

func enumValue(value, kind string) (any, error) {
	switch kind {
	case "", "text":
		return value, nil
	case "number":
		n, e := strconv.ParseFloat(value, 64)
		if e != nil || math.IsInf(n, 0) || math.IsNaN(n) {
			return nil, errors.New("数值枚举必须全部为有效数值")
		}
		return n, nil
	case "bool":
		if value == "true" {
			return true, nil
		}
		if value == "false" {
			return false, nil
		}
		return nil, errors.New("布尔枚举只能填写 true 或 false")
	default:
		return nil, errors.New("未知的枚举数据类型")
	}
}

var cellXML = regexp.MustCompile(`(?s)<c\b[^>]*\br="([^"]+)"[^>]*>.*?</c>`)
var valueXML = regexp.MustCompile(`(?s)<v(?:\s[^>]*)?>.*?</v>|<v\s*/>`)
var typeXML = regexp.MustCompile(`\s+t="[^"]*"`)

func escapeXML(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Excelize computes formulas but doesn't persist the result cache. Only generated
// worksheet cells are patched; source ZIP entries are never copied to the output.
func patchCaches(data []byte, sheets []string, caches map[string]map[string]string) ([]byte, error) {
	z, e := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if e != nil {
		return nil, e
	}
	var out bytes.Buffer
	w := zip.NewWriter(&out)
	for _, entry := range z.File {
		r, e := entry.Open()
		if e != nil {
			return nil, e
		}
		content, e := io.ReadAll(r)
		r.Close()
		if e != nil {
			return nil, e
		}
		for i, sn := range sheets {
			if entry.Name == fmt.Sprintf("xl/worksheets/sheet%d.xml", i+1) && len(caches[sn]) > 0 {
				content = cellXML.ReplaceAllFunc(content, func(cell []byte) []byte {
					m := cellXML.FindSubmatch(cell)
					val, ok := caches[sn][string(m[1])]
					if !ok || !bytes.Contains(cell, []byte("<f")) {
						return cell
					}
					text := valueXML.ReplaceAllString(string(cell), "")
					end := strings.Index(text, ">")
					open := typeXML.ReplaceAllString(text[:end], "")
					kind := "n"
					if val == "TRUE" || val == "FALSE" {
						kind = "b"
						if val == "TRUE" {
							val = "1"
						} else {
							val = "0"
						}
					} else if _, e := strconv.ParseFloat(val, 64); e != nil {
						kind = "str"
					}
					text = open + ` t="` + kind + `"` + text[end:]
					return []byte(strings.TrimSuffix(text, "</c>") + "<v>" + escapeXML(val) + "</v></c>")
				})
			}
		}
		h := entry.FileHeader
		dest, e := w.CreateHeader(&h)
		if e != nil {
			return nil, e
		}
		if _, e = dest.Write(content); e != nil {
			return nil, e
		}
	}
	if e = w.Close(); e != nil {
		return nil, e
	}
	return out.Bytes(), nil
}
