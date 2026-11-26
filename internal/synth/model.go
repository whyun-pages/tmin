// Package synth generates development fixtures using explicit field rules.
package synth

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/xuri/excelize/v2"
)

const MaxCells = 200000
const MaxFileSize = 32 << 20

type Cell struct {
	Raw     string
	Kind    string
	Formula string
	Covered bool
}

type Column struct {
	Key            string   `json:"key"`
	Sheet          string   `json:"sheet"`
	Index          int      `json:"index"`
	Letter         string   `json:"letter"`
	Name           string   `json:"name"`
	Type           string   `json:"type"`
	NonEmpty       int      `json:"nonEmpty"`
	FormulaCount   int      `json:"formulaCount"`
	FormulaSamples []string `json:"formulaSamples"`
	Covered        bool     `json:"covered,omitempty"`
	// Distinct counts different non-empty values; the values themselves are never exposed.
	Distinct int  `json:"distinct"`
	Rule     Rule `json:"rule"`
}

// MergeRange uses zero-based data coordinates, with row -1 for the header.
type MergeRange struct {
	Row     int `json:"row"`
	Column  int `json:"column"`
	RowSpan int `json:"rowSpan"`
	ColSpan int `json:"colSpan"`
}

type Sheet struct {
	Name          string       `json:"name"`
	Hidden        bool         `json:"hidden"`
	Rows          int          `json:"rows"`
	Columns       []Column     `json:"columns"`
	Data          [][]Cell     `json:"-"`
	Merges        []MergeRange `json:"-"`
	headerCovered []bool
}

type Book struct {
	Name      string   `json:"name"`
	HeaderRow int      `json:"headerRow"`
	Sheets    []Sheet  `json:"sheets"`
	Warnings  []string `json:"warnings"`
	date1904  bool
}

type Rule struct {
	Key        string   `json:"key"`
	Kind       string   `json:"kind"`
	Confirmed  bool     `json:"confirmed"`
	Prefix     string   `json:"prefix"`
	Min        float64  `json:"min"`
	Max        float64  `json:"max"`
	Decimals   int      `json:"decimals"`
	Values     []string `json:"values"`
	ValueType  string   `json:"valueType"`
	Reference  string   `json:"reference"`
	Start      string   `json:"start"`
	End        string   `json:"end"`
	Expression string   `json:"expression"`
	NumericID  bool     `json:"numericId"`
}

type Config struct {
	Version        int      `json:"version"`
	Sheets         []string `json:"sheets"`
	Rules          []Rule   `json:"rules"`
	PreserveBlanks bool     `json:"preserveBlanks"`
	KeepFormulas   bool     `json:"keepFormulas"`
	Reviewed       bool     `json:"reviewed"`
}

func (b *Book) DefaultConfig() Config {
	c := Config{Version: 1, PreserveBlanks: true, KeepFormulas: true}
	for _, s := range b.Sheets {
		if !s.Hidden {
			c.Sheets = append(c.Sheets, s.Name)
		}
		for _, col := range s.Columns {
			c.Rules = append(c.Rules, col.Rule)
		}
	}
	return c
}

func Inspect(data []byte, name string, header int) (*Book, error) {
	if strings.ToLower(filepath.Ext(name)) != ".xlsx" {
		return nil, errors.New("首版仅支持 .xlsx，请先将旧版或宏工作簿另存为 .xlsx")
	}
	if len(data) > MaxFileSize {
		return nil, errors.New("文件超过 32 MB，请拆分后处理")
	}
	if header < 1 || header > 100 {
		return nil, errors.New("表头行必须在 1 到 100 之间")
	}
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, errors.New("无法读取 Excel 压缩包，文件可能损坏或已加密")
	}
	var expanded uint64
	for _, entry := range z.File {
		expanded += entry.UncompressedSize64
		if expanded > 256<<20 {
			return nil, errors.New("解压后文件超过 256 MB，请拆分后处理")
		}
		if strings.Contains(entry.Name, "vbaProject") {
			return nil, errors.New("不支持包含宏的文件，请另存为无宏 .xlsx")
		}
	}
	f, err := excelize.OpenReader(bytes.NewReader(data), excelize.Options{RawCellValue: true, UnzipSizeLimit: 256 << 20, UnzipXMLSizeLimit: 256 << 20})
	if err != nil {
		return nil, errors.New("无法打开工作簿，请检查文件格式、加密和完整性")
	}
	defer f.Close()
	b := &Book{Name: filepath.Base(name), HeaderRow: header, Warnings: []string{"仅保留选中工作表的列名和数据区域。标题行之前的内容、图片、批注、隐藏属性、超链接、外部连接、命名区域和原文件元数据不会复制。", "输出保留行数；可选择保留空值位置。这些结构特征及表名、列名仍可能包含业务信息，请在导出前确认。"}}
	props, err := f.GetWorkbookProps()
	if err != nil {
		return nil, err
	}
	b.date1904 = props.Date1904 != nil && *props.Date1904
	total := 0
	denseTotal := 0
	for _, sn := range f.GetSheetList() {
		rows, e := f.Rows(sn)
		if e != nil {
			return nil, fmt.Errorf("无法读取工作表 %s", sn)
		}
		var raw [][]string
		for rows.Next() {
			r, e := rows.Columns(excelize.Options{RawCellValue: true})
			if e != nil {
				rows.Close()
				return nil, fmt.Errorf("工作表 %s 第 %d 行无法读取：%w", sn, len(raw)+1, e)
			}
			total += len(r)
			if total > MaxCells || len(raw) >= MaxCells {
				rows.Close()
				return nil, fmt.Errorf("读取工作表 %s 第 %d 行时超过 20 万个单元格或行的上限，请拆分后处理", sn, len(raw)+1)
			}
			raw = append(raw, r)
		}
		if e := rows.Error(); e != nil {
			rows.Close()
			return nil, fmt.Errorf("工作表 %s 的行数据无法读取：%w", sn, e)
		}
		rows.Close()
		if len(raw) < header {
			continue
		}
		width := 0
		for _, r := range raw[header-1:] {
			if len(r) > width {
				width = len(r)
			}
		}
		lastRow := len(raw)
		var merges []MergeRange
		headerSources := map[int]string{}
		sourceMerges, e := f.GetMergeCells(sn, true)
		if e != nil {
			return nil, fmt.Errorf("工作表 %s 的合并区域无法读取：%w", sn, e)
		}
		for _, m := range sourceMerges {
			start, end := m.GetStartAxis(), m.GetEndAxis()
			c1, r1, err := excelize.CellNameToCoordinates(start)
			if err != nil {
				return nil, fmt.Errorf("工作表 %s 的合并区域 %s:%s 无效：%w", sn, start, end, err)
			}
			c2, r2, err := excelize.CellNameToCoordinates(end)
			if err != nil {
				return nil, fmt.Errorf("工作表 %s 的合并区域 %s:%s 无效：%w", sn, start, end, err)
			}
			if r1 <= header && r2 > header {
				return nil, fmt.Errorf("工作表 %s 的合并区域 %s:%s 跨过第 %d 行表头，请调整表头位置或该合并区域", sn, start, end, header)
			}
			if r1 < header || (r1 == r2 && c1 == c2) {
				if r1 < header && r2 == header {
					for j := c1 - 1; j < c2; j++ {
						headerSources[j] = start
					}
				}
				continue
			}
			merges = append(merges, MergeRange{Row: r1 - header - 1, Column: c1 - 1, RowSpan: r2 - r1 + 1, ColSpan: c2 - c1 + 1})
			width = max(width, c2)
			lastRow = max(lastRow, r2)
		}
		if width == 0 {
			continue
		}
		if lastRow-header+1 > MaxCells/width {
			lastCell, _ := excelize.CoordinatesToCellName(width, lastRow)
			return nil, fmt.Errorf("工作表 %s 的 A%d:%s 区域超过 20 万个单元格，请移除远端数据后重试", sn, header, lastCell)
		}
		denseTotal += (lastRow - header + 1) * width
		if denseTotal > MaxCells {
			return nil, fmt.Errorf("加入工作表 %s 后，全部工作表的数据区域合计超过 20 万个单元格，请拆分后处理", sn)
		}
		visible, _ := f.GetSheetVisible(sn)
		s := Sheet{Name: sn, Hidden: !visible, Rows: lastRow - header, Columns: []Column{}, Data: make([][]Cell, lastRow-header), Merges: merges, headerCovered: make([]bool, width)}
		for i := range s.Data {
			s.Data[i] = make([]Cell, width)
		}
		for _, m := range merges {
			for i := m.Row; i < m.Row+m.RowSpan; i++ {
				for j := m.Column; j < m.Column+m.ColSpan; j++ {
					if i == m.Row && j == m.Column {
						continue
					}
					if i == -1 {
						s.headerCovered[j] = true
					} else {
						s.Data[i][j] = Cell{Kind: "blank", Covered: true}
					}
				}
			}
		}
		for j := 0; j < width; j++ {
			letter, _ := excelize.ColumnNumberToName(j + 1)
			heading := ""
			if !s.headerCovered[j] {
				if j < len(raw[header-1]) {
					heading = raw[header-1][j]
				}
				axis := fmt.Sprintf("%s%d", letter, header)
				anchor := headerSources[j]
				if anchor != "" {
					axis = anchor
				}
				formula, err := f.GetCellFormula(sn, axis)
				if err != nil {
					return nil, fmt.Errorf("%s!%s 无法读取表头公式：%w", sn, axis, err)
				}
				if formula != "" {
					if anchor != "" {
						return nil, fmt.Errorf("%s!%s 含公式，其合并区域覆盖了第 %d 行表头，请调整表头位置或将公式改为普通字段名", sn, axis, header)
					}
					return nil, fmt.Errorf("%s!%s 的表头含公式，请先改为普通字段名", sn, axis)
				}
			}
			if heading == "" {
				heading = "字段_" + letter
			}
			col := Column{Key: sn + "!" + letter, Sheet: sn, Index: j, Letter: letter, Name: heading, FormulaSamples: []string{}}
			types := map[string]int{}
			distinct := map[string]bool{}
			covered := 0
			for i, row := range s.Data {
				if row[j].Covered {
					covered++
					continue
				}
				v := ""
				rawIndex := i + header
				if rawIndex < len(raw) && j < len(raw[rawIndex]) {
					v = raw[rawIndex][j]
				}
				axis := fmt.Sprintf("%s%d", letter, rawIndex+1)
				formula, e := f.GetCellFormula(sn, axis)
				if e != nil {
					return nil, fmt.Errorf("%s!%s 无法读取公式：%w", sn, axis, e)
				}
				kind := "blank"
				if formula != "" {
					kind = "formula"
					col.FormulaCount++
					if len(col.FormulaSamples) < 3 {
						col.FormulaSamples = append(col.FormulaSamples, formula)
					}
				} else if v != "" {
					t, e := f.GetCellType(sn, axis)
					if e != nil {
						return nil, fmt.Errorf("%s!%s 无法识别单元格类型：%w", sn, axis, e)
					}
					kind = "text"
					if t == excelize.CellTypeBool {
						kind = "bool"
					} else if t == excelize.CellTypeNumber || t == excelize.CellTypeUnset {
						if n, e := strconv.ParseFloat(v, 64); e == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
							kind = "number"
						}
						id, _ := f.GetCellStyle(sn, axis)
						st, _ := f.GetStyle(id)
						if st != nil && isDateStyle(st) {
							kind = "date"
						}
					} else if t == excelize.CellTypeDate {
						kind = "date"
					}
				}
				row[j] = Cell{Raw: v, Kind: kind, Formula: formula}
				if kind != "blank" {
					col.NonEmpty++
					types[kind]++
					distinct[canonical(row[j])] = true
				}
			}
			col.Covered = covered > 0 && covered == s.Rows
			col.Distinct = len(distinct)
			col.Type = "blank"
			if len(types) == 1 {
				for k := range types {
					col.Type = k
				}
			} else if len(types) > 1 {
				col.Type = "mixed"
			}
			r := Rule{Key: col.Key, Kind: "text", Prefix: "测试", Min: 1, Max: 1000, Decimals: 2, Start: "2030-01-01", End: "2030-12-31", Values: []string{}}
			switch col.Type {
			case "number":
				r.Kind = "number"
				r.Decimals = 0
				for _, row := range s.Data {
					if row[j].Kind == "number" {
						n, _ := strconv.ParseFloat(row[j].Raw, 64)
						if n != math.Trunc(n) {
							r.Decimals = 2
							break
						}
					}
				}
			case "bool":
				r.Kind = "bool"
			case "date":
				r.Kind = "date"
			case "mixed":
				r.Kind = "typed"
			}
			lower := strings.ToLower(heading)
			if strings.Contains(heading, "姓名") {
				r.Kind = "name"
			} else if strings.Contains(heading, "地址") || strings.Contains(heading, "住址") {
				r.Kind = "address"
			} else if strings.Contains(heading, "邮箱") {
				r.Kind = "email"
			} else if strings.Contains(heading, "电话") || strings.Contains(heading, "手机") {
				r.Kind = "phone"
			} else if strings.HasSuffix(lower, "id") || strings.Contains(heading, "编号") {
				r.Kind = "pending"
			}
			if col.FormulaCount > 0 {
				r.Kind = "pending"
			}
			col.Rule = r
			s.Columns = append(s.Columns, col)
		}
		b.Sheets = append(b.Sheets, s)
	}
	if len(b.Sheets) == 0 {
		return nil, errors.New("没有找到数据表，请检查表头行设置")
	}
	return b, nil
}

func isDateStyle(s *excelize.Style) bool {
	if (s.NumFmt >= 14 && s.NumFmt <= 22) || (s.NumFmt >= 45 && s.NumFmt <= 47) {
		return true
	}
	if s.CustomNumFmt == nil {
		return false
	}
	t := strings.ToLower(*s.CustomNumFmt)
	// Ignore quoted display literals when inferring types; source formats are never copied.
	var plain strings.Builder
	quoted := false
	escaped := false
	for _, r := range t {
		if escaped {
			escaped = false
			continue
		}
		if r == '\\' {
			escaped = true
			continue
		}
		if r == '"' {
			quoted = !quoted
			continue
		}
		if !quoted {
			plain.WriteRune(r)
		}
	}
	t = plain.String()
	return strings.ContainsAny(t, "ydh")
}

func ConfigJSON(c Config) ([]byte, error) { return json.MarshalIndent(c, "", "  ") }

func ReadConfig(r io.Reader) (Config, error) {
	var c Config
	d := json.NewDecoder(io.LimitReader(r, 2<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, errors.New("配置不是有效的规则文件或包含未知字段")
	}
	if c.Version != 1 {
		return c, errors.New("不支持该配置版本")
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return c, errors.New("配置文件包含多余内容")
	}
	// Imported configurations always require a fresh review in the current workbook.
	c.Reviewed = false
	for i := range c.Rules {
		c.Rules[i].Confirmed = false
	}
	return c, nil
}
