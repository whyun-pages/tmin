package synth

import (
	"fmt"
	"github.com/xuri/excelize/v2"
	"time"
)

// Demo contains invented records only. Loading it never reads a user's file.
func Demo() (*Book, Config, error) {
	f := excelize.NewFile()
	defer f.Close()
	if e := f.SetSheetName("Sheet1", "客户"); e != nil {
		return nil, Config{}, e
	}
	if _, e := f.NewSheet("订单"); e != nil {
		return nil, Config{}, e
	}
	customers := [][]any{{"客户ID", "姓名", "电话", "地址"}, {101, "演示客户甲", "00000000001", "演示地址甲"}, {102, "演示客户乙", "00000000002", "演示地址乙"}, {103, "演示客户丙", "00000000003", "演示地址丙"}}
	orders := [][]any{{"订单ID", "客户ID", "数量", "单价", "总金额", "创建日期", "完成日期", "订单状态"}}
	for i := 0; i < 8; i++ {
		orders = append(orders, []any{1001 + i, 101 + i%3, i + 1, float64(10 + i), nil, time.Date(2025, 1, i+1, 0, 0, 0, 0, time.UTC), time.Date(2025, 1, i+3, 0, 0, 0, 0, time.UTC), "演示状态"})
	}
	for sn, data := range map[string][][]any{"客户": customers, "订单": orders} {
		for i, row := range data {
			if e := f.SetSheetRow(sn, fmt.Sprintf("A%d", i+1), &row); e != nil {
				return nil, Config{}, e
			}
		}
	}
	for i := 2; i <= len(orders); i++ {
		if e := f.SetCellFormula("订单", fmt.Sprintf("E%d", i), fmt.Sprintf("ROUND(C%d*D%d,2)", i, i)); e != nil {
			return nil, Config{}, e
		}
	}
	buf, e := f.WriteToBuffer()
	if e != nil {
		return nil, Config{}, e
	}
	b, e := Inspect(buf.Bytes(), "虚构演示.xlsx", 1)
	if e != nil {
		return nil, Config{}, e
	}
	c := b.DefaultConfig()
	for i := range c.Rules {
		r := &c.Rules[i]
		r.Confirmed = true
		switch r.Key {
		case "客户!A":
			r.Kind = "id"
			r.Prefix = "CUS"
		case "订单!A":
			r.Kind = "id"
			r.Prefix = "ORD"
		case "订单!B":
			r.Kind = "foreign"
			r.Reference = "客户!A"
		case "订单!C":
			r.Kind = "number"
			r.Min = 1
			r.Max = 12
			r.Decimals = 0
		case "订单!D":
			r.Kind = "number"
			r.Min = 10
			r.Max = 200
			r.Decimals = 2
		case "订单!E":
			r.Kind = "formula"
			r.Expression = "ROUND({C}*{D},2)"
		case "订单!F":
			r.Kind = "date"
		case "订单!G":
			r.Kind = "after"
			r.Reference = "订单!F"
			r.Min = 0
			r.Max = 7
		case "订单!H":
			r.Kind = "enum"
			r.Values = []string{"待付款", "已付款", "已取消"}
		}
	}
	return b, c, nil
}
