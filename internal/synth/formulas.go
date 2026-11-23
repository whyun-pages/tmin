package synth

import (
	"errors"
	"fmt"
	"github.com/xuri/efp"
	"github.com/xuri/excelize/v2"
	"strings"
)

// Validate references and cycles before handing formulas to the calculation engine.
// Reject whole-column ranges, names and discarded cells instead of interpreting
// missing source data as zero or attempting unbounded calculations.
func (g *generator) validateFormulaGraph() error {
	deps := map[location][]location{}
	count := 0
	for loc, f := range g.formulas {
		p := efp.ExcelParser()
		for _, token := range p.Parse("=" + f) {
			if token.TType == efp.TokenTypeFunction && token.TSubType == efp.TokenSubTypeStart && !allowedFunctions[strings.ToUpper(token.TValue)] {
				return g.fieldError(loc, fmt.Errorf("不支持函数 %s", token.TValue))
			}
			if token.TType != efp.TokenTypeOperand || token.TSubType != efp.TokenSubTypeRange {
				continue
			}
			sheet, ref := loc.sheet, token.TValue
			if i := strings.LastIndex(ref, "!"); i >= 0 {
				sheet = ref[:i]
				ref = ref[i+1:]
				if strings.HasPrefix(sheet, "'") && strings.HasSuffix(sheet, "'") {
					sheet = strings.ReplaceAll(sheet[1:len(sheet)-1], "''", "'")
				}
			}
			s := g.sheets[sheet]
			if s == nil {
				return g.fieldError(loc, errors.New("公式引用了未选中的工作表"))
			}
			bounds := strings.Split(strings.ReplaceAll(ref, "$", ""), ":")
			if len(bounds) > 2 {
				return g.fieldError(loc, errors.New("不支持三维或多段公式区域"))
			}
			c1, r1, e := excelize.CellNameToCoordinates(bounds[0])
			if e != nil {
				return g.fieldError(loc, errors.New("公式仅支持单元格引用，不支持命名区域或整列引用"))
			}
			c2, r2 := c1, r1
			if len(bounds) == 2 {
				c2, r2, e = excelize.CellNameToCoordinates(bounds[1])
				if e != nil {
					return g.fieldError(loc, errors.New("公式区域必须包含起止单元格"))
				}
			}
			if c1 > c2 {
				c1, c2 = c2, c1
			}
			if r1 > r2 {
				r1, r2 = r2, r1
			}
			if r1 < g.book.HeaderRow || r2 > g.book.HeaderRow+s.Rows || c2 > len(s.Columns) {
				return g.fieldError(loc, fmt.Errorf("%s 的公式引用超出已导出的数据区域，请重新配置", loc.sheet))
			}
			count += (r2 - r1 + 1) * (c2 - c1 + 1)
			if count > 2000000 {
				return g.fieldError(loc, errors.New("公式引用总量超过 200 万个单元格，请缩小公式区域或拆分处理"))
			}
			for r := r1; r <= r2; r++ {
				if r == g.book.HeaderRow {
					continue
				}
				for c := c1; c <= c2; c++ {
					target := location{sheet, r - g.book.HeaderRow - 1, c - 1}
					if _, ok := g.formulas[target]; ok {
						deps[loc] = append(deps[loc], target)
					}
				}
			}
		}
	}
	state := map[location]int{}
	var visit func(location, int) error
	visit = func(loc location, depth int) error {
		if state[loc] == 2 {
			return nil
		}
		if state[loc] == 1 {
			return g.fieldError(loc, fmt.Errorf("%s 第 %d 行的公式存在循环依赖", loc.sheet, loc.row+g.book.HeaderRow+1))
		}
		if depth > 512 {
			return g.fieldError(loc, errors.New("公式依赖超过 512 层，请简化计算"))
		}
		state[loc] = 1
		for _, target := range deps[loc] {
			if e := visit(target, depth+1); e != nil {
				return e
			}
		}
		state[loc] = 2
		return nil
	}
	for loc := range g.formulas {
		if e := visit(loc, 0); e != nil {
			return e
		}
	}
	return nil
}
