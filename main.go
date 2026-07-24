// Command mysql_slow_log_analyze 解析 MySQL 慢查询日志，按 SQL 指纹聚合，
// 产出 HTML 分析报告与 Excel 明细。
//
// 用法：
//
//	go run . --input logs/slow.log --outdir out --top 20
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mysql_slow_log_analyze/internal/aggregator"
	"mysql_slow_log_analyze/internal/export"
	"mysql_slow_log_analyze/internal/model"
	"mysql_slow_log_analyze/internal/parser"
	"mysql_slow_log_analyze/internal/report"
)

func main() {
	input := flag.String("input", "logs/slow.log", "慢查询日志文件路径")
	outdir := flag.String("outdir", "out", "输出目录（不存在则创建）")
	top := flag.Int("top", 20, "各榜单 / 图表展示的 Top N")
	htmlName := flag.String("html", "report.html", "HTML 报告文件名")
	xlsxName := flag.String("xlsx", "report.xlsx", "Excel 文件名")
	startStr := flag.String("start", "", "只分析该时间起（含）之后的记录，格式 \"2006-01-02 15:04:05\" 或 \"2006-01-02\"")
	endStr := flag.String("end", "", "只分析该时间止（含）之前的记录，格式同 --start")
	flag.Parse()

	start, err := parseBound(*startStr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误: --start 时间格式无效，应为 \"2006-01-02 15:04:05\" 或 \"2006-01-02\":", err)
		os.Exit(1)
	}
	end, err := parseBound(*endStr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "错误: --end 时间格式无效，应为 \"2006-01-02 15:04:05\" 或 \"2006-01-02\":", err)
		os.Exit(1)
	}

	if err := run(*input, *outdir, *htmlName, *xlsxName, *top, start, end); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

// parseBound 解析时间段边界。空串返回零值（表示不限制）。
// 先试完整时间格式，再试仅日期格式（按本地时区解释，与日志时区比较安全）。
func parseBound(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, nil
	}
	if t, err := time.ParseInLocation("2006-01-02 15:04:05", s, time.Local); err == nil {
		return t, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, err
	}
	return t, nil
}

// inRange 判断记录时间是否落在 [start, end] 闭区间内（边界零值表示该侧不限制）。
// 记录时间为零值（无 # Time 行）时，只要设置了任一边界就排除。
func inRange(t, start, end time.Time) bool {
	if start.IsZero() && end.IsZero() {
		return true
	}
	if t.IsZero() {
		return false
	}
	if !start.IsZero() && t.Before(start) {
		return false
	}
	if !end.IsZero() && t.After(end) {
		return false
	}
	return true
}

// timeRangeLabel 生成用于报告 / 终端展示的时间区间说明；未设置任何边界时返回空串。
func timeRangeLabel(start, end time.Time) string {
	if start.IsZero() && end.IsZero() {
		return ""
	}
	const layout = "2006-01-02 15:04:05"
	s, e := "最早", "最晚"
	if !start.IsZero() {
		s = start.Format(layout)
	}
	if !end.IsZero() {
		e = end.Format(layout)
	}
	return s + " ~ " + e
}

// stampName 在文件名扩展名前插入时间戳：report.html -> report_20060102_150405.html。
func stampName(name, ts string) string {
	ext := filepath.Ext(name)
	base := name[:len(name)-len(ext)]
	return base + "_" + ts + ext
}

func run(input, outdir, htmlName, xlsxName string, top int, rangeStart, rangeEnd time.Time) error {
	start := time.Now()

	f, err := os.Open(input)
	if err != nil {
		return fmt.Errorf("打开输入文件失败: %w", err)
	}
	defer f.Close()

	if err := os.MkdirAll(outdir, 0o755); err != nil {
		return fmt.Errorf("创建输出目录失败: %w", err)
	}

	timeRange := timeRangeLabel(rangeStart, rangeEnd)

	// 解析 → 聚合（按时间区间过滤）。
	fmt.Printf("正在解析 %s ...\n", input)
	if timeRange != "" {
		fmt.Printf("时间区间过滤   : %s\n", timeRange)
	}
	agg := aggregator.New()
	p := parser.New(f)
	if err := p.Each(func(e *model.Entry) {
		if inRange(e.Time, rangeStart, rangeEnd) {
			agg.Add(e)
		}
	}); err != nil {
		return fmt.Errorf("解析日志失败: %w", err)
	}
	stats, summary := agg.Finalize()
	summary.ParseErrors = p.ParseErrors

	// 输出文件名插入运行时间戳，避免多次分析互相覆盖。
	ts := start.Format("20060102_150405")
	htmlPath := filepath.Join(outdir, stampName(htmlName, ts))
	xlsxPath := filepath.Join(outdir, stampName(xlsxName, ts))
	if err := export.WriteXLSX(xlsxPath, stats, summary); err != nil {
		return fmt.Errorf("写 Excel 失败: %w", err)
	}
	if err := report.Write(htmlPath, stats, summary, top, timeRange); err != nil {
		return fmt.Errorf("写 HTML 报告失败: %w", err)
	}

	printSummary(stats, summary, htmlPath, xlsxPath, top, time.Since(start))
	return nil
}

// printSummary 在 stdout 打印汇总与 Top N 总耗时榜。
func printSummary(stats []*model.FingerprintStat, s *model.Summary, htmlPath, xlsxPath string, top int, elapsed time.Duration) {
	fmt.Println()
	fmt.Println("========== 慢查询分析汇总 ==========")
	fmt.Printf("总记录数        : %d\n", s.TotalRecords)
	fmt.Printf("解析错误数      : %d\n", s.ParseErrors)
	fmt.Printf("不同 SQL 指纹数 : %d\n", s.DistinctPrints)
	if !s.TimeSpanStart.IsZero() {
		fmt.Printf("时间跨度        : %s ~ %s\n",
			s.TimeSpanStart.Format("2006-01-02 15:04:05"),
			s.TimeSpanEnd.Format("2006-01-02 15:04:05"))
	}
	fmt.Printf("慢查询总耗时    : %.1f s\n", s.TotalQueryTime)
	fmt.Printf("平均 / 最大耗时 : %.4f s / %.3f s\n", s.AvgQueryTime(), s.MaxQueryTime)
	fmt.Printf("锁等待总/最大   : %.1f s / %.3f s\n", s.TotalLockTime, s.MaxLockTime)
	fmt.Printf("来源 IP 数      : %d\n", len(s.ByIP))

	bySum := make([]*model.FingerprintStat, len(stats))
	copy(bySum, stats)
	sort.Slice(bySum, func(i, j int) bool { return bySum[i].Sum > bySum[j].Sum })

	n := top
	if n > len(bySum) {
		n = len(bySum)
	}
	fmt.Printf("\n--- Top %d 总耗时指纹 ---\n", n)
	for i := 0; i < n; i++ {
		st := bySum[i]
		fmt.Printf("%2d. [%s] count=%d sum=%.1fs avg=%.4fs p95=%.4fs max=%.3fs examRatio=%.0f\n    %s\n",
			i+1, st.SQLType, st.Count, st.Sum, st.Avg, st.P95, st.Max, st.ExamRatio(),
			truncate(st.Fingerprint, 100))
	}

	// Top 5 来源 IP（按总耗时）。
	if len(s.ByIP) > 0 {
		ips := make([]*model.IPStat, 0, len(s.ByIP))
		for _, v := range s.ByIP {
			ips = append(ips, v)
		}
		sort.Slice(ips, func(i, j int) bool { return ips[i].SumQueryTime > ips[j].SumQueryTime })
		m := 5
		if m > len(ips) {
			m = len(ips)
		}
		fmt.Printf("\n--- Top %d 来源 IP（按总耗时）---\n", m)
		for i := 0; i < m; i++ {
			v := ips[i]
			fmt.Printf("%2d. %-18s count=%d sum=%.1fs avg=%.4fs max=%.3fs lock=%.1fs prints=%d\n",
				i+1, v.IP, v.Count, v.SumQueryTime, v.AvgQueryTime(), v.MaxQueryTime, v.SumLock, v.DistinctPrints)
		}
	}

	fmt.Printf("\n耗时 %s\n", elapsed.Round(time.Millisecond))
	fmt.Printf("HTML 报告 : %s\n", htmlPath)
	fmt.Printf("Excel明细 : %s\n", xlsxPath)
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
