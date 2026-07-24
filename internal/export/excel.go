// Package export 把聚合结果写出为 Excel 明细文档。
package export

import (
	"sort"
	"time"

	"github.com/xuri/excelize/v2"

	"mysql_slow_log_analyze/internal/model"
)

const (
	sheetDetail  = "指纹汇总"
	sheetSummary = "全局汇总"
	sheetIP      = "IP来源汇总"
	timeFmt      = "2006-01-02 15:04:05"
)

// WriteXLSX 把指纹聚合明细与全局汇总写入 xlsx 文件。
// stats 会按总耗时（Sum）降序排列后写出。
func WriteXLSX(path string, stats []*model.FingerprintStat, summary *model.Summary) error {
	// 按总耗时降序——最该优化的 SQL 排在最前。
	sort.Slice(stats, func(i, j int) bool { return stats[i].Sum > stats[j].Sum })

	f := excelize.NewFile()
	defer f.Close()

	if err := writeDetailSheet(f, stats); err != nil {
		return err
	}
	if err := writeSummarySheet(f, summary); err != nil {
		return err
	}
	if err := writeIPSheet(f, summary); err != nil {
		return err
	}

	// 删除默认 Sheet1，把明细设为活动 sheet。
	if idx, err := f.GetSheetIndex(sheetDetail); err == nil {
		f.SetActiveSheet(idx)
	}
	f.DeleteSheet("Sheet1")

	return f.SaveAs(path)
}

var detailHeaders = []string{
	"Rank", "FingerprintID", "SQLType", "Count", "Sum(s)总耗时",
	"Min(s)", "Max(s)", "Avg(s)", "P50(s)", "P95(s)",
	"AvgLock(s)平均锁等待", "P95Lock(s)P95锁等待", "MaxLock(s)最大锁等待",
	"AvgRowsExamined平均扫描行", "AvgRowsSent平均返回行", "ExamRatio扫描放大比",
	"FirstSeen首次", "LastSeen末次", "Fingerprint指纹", "SampleSQL样本(最慢一条)",
}

func writeDetailSheet(f *excelize.File, stats []*model.FingerprintStat) error {
	if _, err := f.NewSheet(sheetDetail); err != nil {
		return err
	}

	// 表头。
	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"4472C4"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	for i, h := range detailHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(sheetDetail, cell, h)
	}
	f.SetCellStyle(sheetDetail, "A1", mustCell(len(detailHeaders), 1), headerStyle)

	// 保留 2 位小数的耗时样式。
	numStyle, _ := f.NewStyle(&excelize.Style{CustomNumFmt: strptr("0.0000")})
	ratioStyle, _ := f.NewStyle(&excelize.Style{CustomNumFmt: strptr("0.0")})

	for i, s := range stats {
		row := i + 2
		set := func(col int, v interface{}) {
			cell, _ := excelize.CoordinatesToCellName(col, row)
			f.SetCellValue(sheetDetail, cell, v)
		}
		set(1, i+1)
		set(2, s.ID)
		set(3, s.SQLType)
		set(4, s.Count)
		set(5, round2(s.Sum))
		set(6, s.Min)
		set(7, s.Max)
		set(8, s.Avg)
		set(9, s.P50)
		set(10, s.P95)
		set(11, round4(s.AvgLock))
		set(12, round4(s.P95Lock))
		set(13, round4(s.MaxLock))
		set(14, round2(s.AvgRowsExamined()))
		set(15, round2(s.AvgRowsSent()))
		set(16, round2(s.ExamRatio()))
		set(17, fmtTime(s.FirstSeen))
		set(18, fmtTime(s.LastSeen))
		set(19, s.Fingerprint)
		set(20, s.SampleSQL)
	}

	// 数字列样式（Min..MaxLock 共 8 列，第 6..13 列）；扫描放大比列（第 16 列）。
	if len(stats) > 0 {
		last := len(stats) + 1
		f.SetCellStyle(sheetDetail, "F2", mustCell(13, last), numStyle)
		f.SetCellStyle(sheetDetail, mustCell(16, 2), mustCell(16, last), ratioStyle)
	}

	// 列宽 + 冻结首行。
	f.SetColWidth(sheetDetail, "A", "A", 6)
	f.SetColWidth(sheetDetail, "B", "B", 18)
	f.SetColWidth(sheetDetail, "C", "C", 9)
	f.SetColWidth(sheetDetail, "D", "P", 14)
	f.SetColWidth(sheetDetail, "Q", "R", 20)
	f.SetColWidth(sheetDetail, "S", "S", 60)
	f.SetColWidth(sheetDetail, "T", "T", 80)
	f.SetPanes(sheetDetail, &excelize.Panes{
		Freeze:      true,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
	})
	// 开启自动筛选。
	f.AutoFilter(sheetDetail, "A1:"+mustCell(len(detailHeaders), 1), []excelize.AutoFilterOptions{})

	return nil
}

func writeSummarySheet(f *excelize.File, s *model.Summary) error {
	if _, err := f.NewSheet(sheetSummary); err != nil {
		return err
	}
	rows := [][]interface{}{
		{"指标", "值"},
		{"成功解析记录数", s.TotalRecords},
		{"解析错误数", s.ParseErrors},
		{"不同指纹数", s.DistinctPrints},
		{"时间跨度起", fmtTime(s.TimeSpanStart)},
		{"时间跨度止", fmtTime(s.TimeSpanEnd)},
		{"慢查询总耗时(s)", round2(s.TotalQueryTime)},
		{"平均耗时(s)", round4(s.AvgQueryTime())},
		{"单条最大耗时(s)", round4(s.MaxQueryTime)},
		{"锁等待总耗时(s)", round2(s.TotalLockTime)},
		{"单条最大锁等待(s)", round4(s.MaxLockTime)},
		{"来源 IP 数", int64(len(s.ByIP))},
	}
	// 类型分布。
	rows = append(rows, []interface{}{"", ""}, []interface{}{"SQL类型", "记录数"})
	types := make([]string, 0, len(s.ByType))
	for k := range s.ByType {
		types = append(types, k)
	}
	sort.Slice(types, func(i, j int) bool { return s.ByType[types[i]] > s.ByType[types[j]] })
	for _, k := range types {
		rows = append(rows, []interface{}{k, s.ByType[k]})
	}

	for r, row := range rows {
		for c, v := range row {
			cell, _ := excelize.CoordinatesToCellName(c+1, r+1)
			f.SetCellValue(sheetSummary, cell, v)
		}
	}
	headerStyle, _ := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	f.SetCellStyle(sheetSummary, "A1", "B1", headerStyle)
	f.SetColWidth(sheetSummary, "A", "A", 22)
	f.SetColWidth(sheetSummary, "B", "B", 26)
	return nil
}

var ipHeaders = []string{
	"Rank", "IP", "Count慢查询数", "Sum(s)总耗时", "Avg(s)平均耗时",
	"Max(s)最大耗时", "Lock(s)锁等待合计", "DistinctPrints涉及指纹数",
}

// writeIPSheet 写出按来源 IP 聚合的汇总 sheet，按总耗时降序。
func writeIPSheet(f *excelize.File, s *model.Summary) error {
	if _, err := f.NewSheet(sheetIP); err != nil {
		return err
	}

	ips := make([]*model.IPStat, 0, len(s.ByIP))
	for _, v := range s.ByIP {
		ips = append(ips, v)
	}
	sort.Slice(ips, func(i, j int) bool { return ips[i].SumQueryTime > ips[j].SumQueryTime })

	headerStyle, _ := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Color: "FFFFFF"},
		Fill:      excelize.Fill{Type: "pattern", Color: []string{"4472C4"}, Pattern: 1},
		Alignment: &excelize.Alignment{Horizontal: "center", Vertical: "center"},
	})
	for i, h := range ipHeaders {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		f.SetCellValue(sheetIP, cell, h)
	}
	f.SetCellStyle(sheetIP, "A1", mustCell(len(ipHeaders), 1), headerStyle)

	numStyle, _ := f.NewStyle(&excelize.Style{CustomNumFmt: strptr("0.0000")})

	for i, v := range ips {
		row := i + 2
		set := func(col int, val interface{}) {
			cell, _ := excelize.CoordinatesToCellName(col, row)
			f.SetCellValue(sheetIP, cell, val)
		}
		set(1, i+1)
		set(2, v.IP)
		set(3, v.Count)
		set(4, round2(v.SumQueryTime))
		set(5, round4(v.AvgQueryTime()))
		set(6, round4(v.MaxQueryTime))
		set(7, round2(v.SumLock))
		set(8, v.DistinctPrints)
	}

	// 平均 / 最大耗时列（D..F，第 4..6 列）用 4 位小数样式。
	if len(ips) > 0 {
		last := len(ips) + 1
		f.SetCellStyle(sheetIP, mustCell(4, 2), mustCell(6, last), numStyle)
	}

	f.SetColWidth(sheetIP, "A", "A", 6)
	f.SetColWidth(sheetIP, "B", "B", 22)
	f.SetColWidth(sheetIP, "C", "H", 16)
	f.SetPanes(sheetIP, &excelize.Panes{
		Freeze:      true,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
	})
	f.AutoFilter(sheetIP, "A1:"+mustCell(len(ipHeaders), 1), []excelize.AutoFilterOptions{})
	return nil
}

func mustCell(col, row int) string {
	c, _ := excelize.CoordinatesToCellName(col, row)
	return c
}

func fmtTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(timeFmt)
}

func strptr(s string) *string { return &s }

func round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }
func round4(f float64) float64 { return float64(int64(f*10000+0.5)) / 10000 }
