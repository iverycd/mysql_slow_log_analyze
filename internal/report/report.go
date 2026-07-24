// Package report 用 go-echarts 组装单页 HTML 分析报告。
//
// go-echarts 的 Page 只渲染图表，不支持插入自定义 HTML 区块。因此这里
// 先渲染 Page 得到完整图表页面，再抽出其 <head>（echarts 脚本引用）与
// <body>（图表 div + 初始化脚本），用外层模板包裹汇总卡与分析结论文案，
// 拼成完整报告页面。
package report

import (
	"bytes"
	_ "embed"
	"fmt"
	"html/template"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/go-echarts/go-echarts/v2/charts"
	"github.com/go-echarts/go-echarts/v2/components"
	"github.com/go-echarts/go-echarts/v2/opts"

	"mysql_slow_log_analyze/internal/model"
)

// echartsJS 内嵌 ECharts 运行库，使报告在离线环境下也能正常渲染，
// 不依赖任何外部 CDN。
//
//go:embed assets/echarts.min.js
var echartsJS string

// 类型配色，供散点图按 SQL 类型着色。
var typeColors = map[string]string{
	"SELECT": "#5470c6",
	"UPDATE": "#ee6666",
	"DELETE": "#fac858",
	"INSERT": "#91cc75",
	"CALL":   "#73c0de",
	"OTHER":  "#9a60b4",
}

// Write 生成 HTML 报告到 path。topN 控制各榜单展示条数。
// timeRange 为可选的分析时间区间说明（如未指定过滤则传空串）。
func Write(path string, stats []*model.FingerprintStat, s *model.Summary, topN int, timeRange string) error {
	page := components.NewPage()
	page.PageTitle = "MySQL 慢查询分析报告"

	page.AddCharts(
		scatterChart(stats),
		topSumBar(stats, topN),
		topMaxBar(stats, topN),
		lockBar(stats, topN),
		hourTrend(s),
		typePie(s),
		examRatioBar(stats, topN),
		ipBar(s, topN),
	)

	var chartsBuf bytes.Buffer
	if err := page.Render(&chartsBuf); err != nil {
		return err
	}
	rendered := chartsBuf.String()

	head := sliceBetween(rendered, "<head>", "</head>")
	// 离线化：把引用 CDN 的 echarts <script src=...> 替换为内联脚本，
	// 使报告在无网络环境下也能渲染。
	head = inlineECharts(head)

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	data := pageData{
		Cards:     buildCards(s),
		Insights:  toHTML(buildInsights(stats, s)),
		Head:      template.HTML(head),
		Charts:    template.HTML(sliceBetween(rendered, "<body>", "</body>")),
		Table:     buildTableRows(stats, 20),
		IPRows:    buildIPRows(s, topN),
		TimeRange: timeRange,
	}
	return pageTmpl.Execute(f, data)
}

type card struct {
	Label string
	Value string
}

type pageData struct {
	Cards     []card
	Insights  []template.HTML
	Head      template.HTML
	Charts    template.HTML
	Table     []tableRow
	IPRows    []ipRow
	TimeRange string // 若指定了分析时间区间，展示在报告头部；为空则不显示
}

// ipRow 是「来源 IP」汇总表的一行。数值字段用于前端排序，与展示分离。
type ipRow struct {
	Rank           int
	IP             string
	Count          int64
	Sum            float64
	Avg            float64
	Max            float64
	Lock           float64
	DistinctPrints int
}

// tableRow 是明细表格的一行。数值字段（用于前端排序）与展示字符串分开，
// 避免前端从格式化文本里反解析。
type tableRow struct {
	Rank            int
	ID              string
	SQLType         string
	Count           int64
	Sum             float64
	Min             float64
	Max             float64
	Avg             float64
	P95             float64
	AvgLock         float64
	P95Lock         float64
	MaxLock         float64
	AvgRowsExamined float64
	AvgRowsSent     float64
	FirstSeen       string
	LastSeen        string
	SampleSQL       string // 完整样本 SQL，放入单元格 title 供悬停查看
	SampleSQLShort  string // 截断后的展示文本
}

// buildTableRows 取按总耗时降序的前 n 行，供 HTML 明细表格展示。
func buildTableRows(stats []*model.FingerprintStat, n int) []tableRow {
	sorted := sortedCopy(stats, func(a, b *model.FingerprintStat) bool { return a.Sum > b.Sum })
	if len(sorted) > n {
		sorted = sorted[:n]
	}
	rows := make([]tableRow, len(sorted))
	for i, st := range sorted {
		rows[i] = tableRow{
			Rank:            i + 1,
			ID:              st.ID,
			SQLType:         st.SQLType,
			Count:           st.Count,
			Sum:             round2(st.Sum),
			Min:             round4(st.Min),
			Max:             round4(st.Max),
			Avg:             round4(st.Avg),
			P95:             round4(st.P95),
			AvgLock:         round4(st.AvgLock),
			P95Lock:         round4(st.P95Lock),
			MaxLock:         round4(st.MaxLock),
			AvgRowsExamined: round2(st.AvgRowsExamined()),
			AvgRowsSent:     round2(st.AvgRowsSent()),
			FirstSeen:       timeStr(st.FirstSeen),
			LastSeen:        timeStr(st.LastSeen),
			SampleSQL:       st.SampleSQL,
			SampleSQLShort:  truncateRunes(st.SampleSQL, 120),
		}
	}
	return rows
}

// buildIPRows 取按总耗时降序的前 n 个来源 IP，供 HTML「来源 IP」表格展示。
func buildIPRows(s *model.Summary, n int) []ipRow {
	ips := make([]*model.IPStat, 0, len(s.ByIP))
	for _, v := range s.ByIP {
		ips = append(ips, v)
	}
	sort.Slice(ips, func(i, j int) bool { return ips[i].SumQueryTime > ips[j].SumQueryTime })
	if len(ips) > n {
		ips = ips[:n]
	}
	rows := make([]ipRow, len(ips))
	for i, v := range ips {
		rows[i] = ipRow{
			Rank:           i + 1,
			IP:             v.IP,
			Count:          v.Count,
			Sum:            round2(v.SumQueryTime),
			Avg:            round4(v.AvgQueryTime()),
			Max:            round4(v.MaxQueryTime),
			Lock:           round2(v.SumLock),
			DistinctPrints: v.DistinctPrints,
		}
	}
	return rows
}

func toHTML(ss []string) []template.HTML {
	out := make([]template.HTML, len(ss))
	for i, s := range ss {
		out[i] = template.HTML(s)
	}
	return out
}

func buildCards(s *model.Summary) []card {
	return []card{
		{"慢查询总记录数", humanInt(s.TotalRecords)},
		{"不同 SQL 指纹数", humanInt(int64(s.DistinctPrints))},
		{"慢查询总耗时", fmt.Sprintf("%.0f s", s.TotalQueryTime)},
		{"平均耗时", fmt.Sprintf("%.4f s", s.AvgQueryTime())},
		{"单条最大耗时", fmt.Sprintf("%.3f s", s.MaxQueryTime)},
		{"锁等待总耗时", fmt.Sprintf("%.0f s", s.TotalLockTime)},
		{"单条最大锁等待", fmt.Sprintf("%.3f s", s.MaxLockTime)},
		{"来源 IP 数", humanInt(int64(len(s.ByIP)))},
		{"解析错误数", humanInt(s.ParseErrors)},
		{"时间跨度起", timeStr(s.TimeSpanStart)},
		{"时间跨度止", timeStr(s.TimeSpanEnd)},
	}
}

func timeStr(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.Format("2006-01-02 15:04:05")
}

// ---------- 各图表 ----------

// scatterChart 核心散点图：以指纹为点。X=Count（对数轴），Y=Avg 耗时，
// 点大小随总耗时 Sum，颜色按 SQL 类型分系列。tooltip 显示指纹与关键指标。
func scatterChart(stats []*model.FingerprintStat) *charts.Scatter {
	sc := charts.NewScatter()
	sc.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{Width: "1360px", Height: "620px"}),
		charts.WithTitleOpts(opts.Title{
			Title:    "SQL 指纹分布散点图（核心）",
			Subtitle: "X=出现次数(对数)  Y=平均耗时(s)  点越大=总耗时越高  右上角=既频繁又慢，最该优化",
			Top:      "2%",
		}),
		// 绘图区顶部留出充足空间给标题 + 副标题 + 图例，避免与坐标轴名称重叠。
		charts.WithGridOpts(opts.Grid{Top: "24%", Left: "6%", Right: "4%", ContainLabel: opts.Bool(true)}),
		charts.WithXAxisOpts(opts.XAxis{Name: "出现次数", Type: "log", Scale: opts.Bool(true), NameGap: 26}),
		charts.WithYAxisOpts(opts.YAxis{Name: "平均耗时(s)", Type: "value", Scale: opts.Bool(true)}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(true), Top: "14%"}),
		charts.WithDataZoomOpts(opts.DataZoom{Type: "inside"}),
		charts.WithTooltipOpts(opts.Tooltip{
			Show: opts.Bool(true),
			// Enterable 让鼠标可从数据点移入 tooltip，点击其中的「复制 SQL」按钮。
			Enterable: opts.Bool(true),
			Trigger:   "item",
			Formatter: opts.FuncOpts(`function(p){
				var v=p.value;
				var sql=String(v[3]==null?'':v[3]);
				var sqlBox='<div style="max-width:560px;max-height:200px;overflow:auto;white-space:pre-wrap;'
					+'word-break:break-all;font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12px;'
					+'background:#f6f8fa;border-radius:4px;padding:6px 8px;margin:6px 0;color:#24292f;">'
					+sql.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;')+'</div>';
				var btn='<button class="ds-copy-sql" data-sql="'+encodeURIComponent(sql)+'" '
					+'onclick="__copySQL(this)">复制 SQL</button>';
				return '类型: '+p.seriesName+'<br/>'
					+'出现次数: '+v[0]+'<br/>'
					+'平均耗时: '+v[1]+' s<br/>'
					+'P95: '+v[5]+' s<br/>'
					+'最大: '+v[4]+' s<br/>'
					+'总耗时: '+v[2]+' s'
					+sqlBox+btn;
			}`),
		}),
	)

	var maxSum float64
	for _, st := range stats {
		if st.Sum > maxSum {
			maxSum = st.Sum
		}
	}

	byType := map[string][]opts.ScatterData{}
	order := []string{}
	for _, st := range stats {
		size := 6.0
		if maxSum > 0 {
			size = 6 + 34*(st.Sum/maxSum) // 6..40
		}
		d := opts.ScatterData{
			// v[3] 传完整指纹，便于在 tooltip 中一键复制整条 SQL。
			Value:      []interface{}{st.Count, round4(st.Avg), round2(st.Sum), st.Fingerprint, fmtf(st.Max), fmtf(st.P95)},
			SymbolSize: int(size),
		}
		if _, ok := byType[st.SQLType]; !ok {
			order = append(order, st.SQLType)
		}
		byType[st.SQLType] = append(byType[st.SQLType], d)
	}
	sort.Strings(order)
	for _, tp := range order {
		color := typeColors[tp]
		if color == "" {
			color = typeColors["OTHER"]
		}
		sc.AddSeries(tp, byType[tp],
			charts.WithItemStyleOpts(opts.ItemStyle{Color: color, Opacity: opts.Float(0.7)}))
	}
	return sc
}

// horizontalBar 构造一个横向柱状图的通用逻辑。
func horizontalBar(title, subtitle, seriesName, axisName, color string,
	top []*model.FingerprintStat, valOf func(*model.FingerprintStat) float64) *charts.Bar {

	labels := make([]string, len(top))
	vals := make([]opts.BarData, len(top))
	// 反向填充，使数值最大的条目显示在顶部。
	// Y 轴类目名传【完整指纹】，展示时由 axisLabel formatter 截断；
	// 这样 tooltip(item 触发) 的 params.name 就是完整 SQL，可整条复制。
	for i, st := range top {
		j := len(top) - 1 - i
		labels[j] = st.Fingerprint
		vals[j] = opts.BarData{Value: valOf(st)}
	}
	bar := charts.NewBar()
	bar.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{Width: "1360px", Height: "660px"}),
		charts.WithTitleOpts(opts.Title{Title: title, Subtitle: subtitle, Top: "2%"}),
		charts.WithTooltipOpts(opts.Tooltip{
			Show: opts.Bool(true),
			// item 触发 + 可进入，让鼠标移入 tooltip 点击「复制 SQL」按钮。
			Enterable: opts.Bool(true),
			Trigger:   "item",
			Formatter: opts.FuncOpts(`function(p){
				var sql=String(p.name==null?'':p.name);
				var sqlBox='<div style="max-width:560px;max-height:200px;overflow:auto;white-space:pre-wrap;'
					+'word-break:break-all;font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12px;'
					+'background:#f6f8fa;border-radius:4px;padding:6px 8px;margin:6px 0;color:#24292f;">'
					+sql.replace(/&/g,'&amp;').replace(/</g,'&lt;').replace(/>/g,'&gt;')+'</div>';
				var btn='<button class="ds-copy-sql" data-sql="'+encodeURIComponent(sql)+'" '
					+'onclick="__copySQL(this)">复制 SQL</button>';
				return p.marker+p.seriesName+': <b>'+p.value+'</b>'+sqlBox+btn;
			}`),
		}),
		charts.WithXAxisOpts(opts.XAxis{Name: axisName}),
		// 顶部留白给标题 + 副标题；左侧留足空间给较长的指纹标签。
		charts.WithGridOpts(opts.Grid{Top: "16%", Left: "22%", Right: "5%", ContainLabel: opts.Bool(true)}),
		// Y 轴标签过长时截断显示（完整内容在 tooltip 中，可复制）。
		charts.WithYAxisOpts(opts.YAxis{
			AxisLabel: &opts.AxisLabel{
				Show:      opts.Bool(true),
				Width:     320,
				Overflow:  "truncate",
				Formatter: opts.FuncOpts(`function(v){return v.length>50?v.slice(0,50)+'…':v;}`),
			},
		}),
	)
	bar.SetXAxis(labels).AddSeries(seriesName, vals,
		charts.WithItemStyleOpts(opts.ItemStyle{Color: color}))
	bar.XYReversal()
	return bar
}

func topSumBar(stats []*model.FingerprintStat, topN int) *charts.Bar {
	top := topBy(stats, topN, func(a, b *model.FingerprintStat) bool { return a.Sum > b.Sum })
	return horizontalBar(
		fmt.Sprintf("Top %d 总耗时指纹（最该优化）", topN),
		"总耗时 = 出现次数 × 平均耗时，代表对数据库的整体压力",
		"总耗时(s)", "总耗时(s)", "#5470c6", top,
		func(s *model.FingerprintStat) float64 { return round2(s.Sum) })
}

func topMaxBar(stats []*model.FingerprintStat, topN int) *charts.Bar {
	top := topBy(stats, topN, func(a, b *model.FingerprintStat) bool { return a.Max > b.Max })
	return horizontalBar(
		fmt.Sprintf("Top %d 单条最慢指纹（尾延迟）", topN),
		"抓偶发的极端慢查询",
		"最大耗时(s)", "最大耗时(s)", "#ee6666", top,
		func(s *model.FingerprintStat) float64 { return round4(s.Max) })
}

func lockBar(stats []*model.FingerprintStat, topN int) *charts.Bar {
	top := topBy(stats, topN, func(a, b *model.FingerprintStat) bool { return a.AvgLock > b.AvgLock })
	return horizontalBar(
		fmt.Sprintf("Top %d 平均锁等待指纹（锁竞争）", topN),
		"平均 Lock_time，值越大越可能长时间等待行锁 / 表锁，检查事务大小与锁竞争",
		"平均锁等待(s)", "平均锁等待(s)", "#73c0de", top,
		func(s *model.FingerprintStat) float64 { return round4(s.AvgLock) })
}

func examRatioBar(stats []*model.FingerprintStat, topN int) *charts.Bar {
	var filtered []*model.FingerprintStat
	for _, st := range stats {
		if st.Count >= 50 {
			filtered = append(filtered, st)
		}
	}
	top := topBy(filtered, topN, func(a, b *model.FingerprintStat) bool { return a.ExamRatio() > b.ExamRatio() })
	return horizontalBar(
		fmt.Sprintf("Top %d 扫描放大比（疑似缺索引）", topN),
		"扫描行数 / 返回行数，比值越大越可能缺索引（仅统计出现≥50次的指纹）",
		"扫描放大比", "扫描放大比", "#fac858", top,
		func(s *model.FingerprintStat) float64 { return round2(s.ExamRatio()) })
}

// ipBar Top N 来源 IP（按总耗时）横向柱状图。
func ipBar(s *model.Summary, topN int) *charts.Bar {
	ips := make([]*model.IPStat, 0, len(s.ByIP))
	for _, v := range s.ByIP {
		ips = append(ips, v)
	}
	sort.Slice(ips, func(i, j int) bool { return ips[i].SumQueryTime > ips[j].SumQueryTime })
	if len(ips) > topN {
		ips = ips[:topN]
	}
	return ipHorizontalBar(
		fmt.Sprintf("Top %d 来源 IP（按总耗时）", topN),
		"按客户端 IP 聚合的慢查询总耗时，定位压力来源应用 / 服务",
		"总耗时(s)", "#91cc75", ips,
		func(v *model.IPStat) float64 { return round2(v.SumQueryTime) })
}

// ipHorizontalBar 为「来源 IP」图定制的横向柱状图：类目名是普通 IP 文本，
// 无需像 SQL 指纹那样截断展示或提供「复制」按钮，tooltip 也用普通格式。
func ipHorizontalBar(title, subtitle, axisName, color string,
	top []*model.IPStat, valOf func(*model.IPStat) float64) *charts.Bar {

	labels := make([]string, len(top))
	vals := make([]opts.BarData, len(top))
	// 反向填充，使数值最大的条目显示在顶部。
	for i, v := range top {
		j := len(top) - 1 - i
		labels[j] = v.IP
		vals[j] = opts.BarData{Value: valOf(v)}
	}
	bar := charts.NewBar()
	bar.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{Width: "1360px", Height: "660px"}),
		charts.WithTitleOpts(opts.Title{Title: title, Subtitle: subtitle, Top: "2%"}),
		charts.WithTooltipOpts(opts.Tooltip{Show: opts.Bool(true), Trigger: "item", Formatter: "{b}: {c}"}),
		charts.WithXAxisOpts(opts.XAxis{Name: axisName}),
		charts.WithGridOpts(opts.Grid{Top: "16%", Left: "16%", Right: "5%", ContainLabel: opts.Bool(true)}),
		charts.WithYAxisOpts(opts.YAxis{AxisLabel: &opts.AxisLabel{Show: opts.Bool(true)}}),
	)
	bar.SetXAxis(labels).AddSeries(axisName, vals,
		charts.WithItemStyleOpts(opts.ItemStyle{Color: color}))
	bar.XYReversal()
	return bar
}

// hourTrend 按小时的慢查询数量 + 总耗时双 Y 轴折线图。
// 直接按记录原时区的整点时间排序 / 格式化，避免运行机器时区造成偏移。
func hourTrend(s *model.Summary) *charts.Line {
	keys := make([]time.Time, 0, len(s.ByHour))
	for h := range s.ByHour {
		keys = append(keys, h)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Before(keys[j]) })

	hours := make([]string, 0, len(keys))
	counts := make([]opts.LineData, 0, len(keys))
	sums := make([]opts.LineData, 0, len(keys))
	for _, k := range keys {
		b := s.ByHour[k]
		hours = append(hours, k.Format("01-02 15:00"))
		counts = append(counts, opts.LineData{Value: b.Count})
		sums = append(sums, opts.LineData{Value: round2(b.SumQueryTime)})
	}

	line := charts.NewLine()
	line.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{Width: "1360px", Height: "520px"}),
		charts.WithTitleOpts(opts.Title{
			Title:    "慢查询时间趋势（按小时）",
			Subtitle: "蓝线=慢查询数量(看左轴)  红线=总耗时(看右轴)  两条线同时抬高的时段=慢查询又多又重，即负载峰值，优先排查该时段业务与资源",
			Top:      "2%",
		}),
		charts.WithTooltipOpts(opts.Tooltip{Show: opts.Bool(true), Trigger: "axis"}),
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(true), Top: "13%"}),
		charts.WithGridOpts(opts.Grid{Top: "24%", Left: "6%", Right: "6%", ContainLabel: opts.Bool(true)}),
		charts.WithXAxisOpts(opts.XAxis{Name: "时间"}),
		charts.WithYAxisOpts(opts.YAxis{Name: "慢查询数量", Type: "value"}, 0),
	)
	// 追加第二个 Y 轴（总耗时），供第二条系列使用。
	line.ExtendYAxis(opts.YAxis{Name: "总耗时(s)", Type: "value", Position: "right"})
	line.SetXAxis(hours).
		AddSeries("慢查询数量", counts,
			charts.WithLineStyleOpts(opts.LineStyle{Color: "#5470c6"})).
		AddSeries("总耗时(s)", sums,
			charts.WithLineStyleOpts(opts.LineStyle{Color: "#ee6666"}),
			charts.WithLineChartOpts(opts.LineChart{YAxisIndex: 1}))
	return line
}

// typePie SQL 类型分布饼图。
func typePie(s *model.Summary) *charts.Pie {
	items := make([]opts.PieData, 0, len(s.ByType))
	for t, c := range s.ByType {
		items = append(items, opts.PieData{Name: t, Value: c})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].Value.(int64) > items[j].Value.(int64)
	})
	pie := charts.NewPie()
	pie.SetGlobalOptions(
		charts.WithInitializationOpts(opts.Initialization{Width: "1360px", Height: "520px"}),
		charts.WithTitleOpts(opts.Title{Title: "SQL 类型分布", Top: "2%"}),
		charts.WithTooltipOpts(opts.Tooltip{Show: opts.Bool(true), Trigger: "item", Formatter: "{b}: {c} ({d}%)"}),
		// 图例放到底部横向排列，避免与顶部标题或饼图扇区标签相互遮挡。
		charts.WithLegendOpts(opts.Legend{Show: opts.Bool(true), Bottom: "3%", Left: "center", Orient: "horizontal"}),
	)
	// 饼图圆心整体下移、半径收紧，为顶部标题和底部图例各留出空间。
	pie.AddSeries("类型", items,
		charts.WithPieChartOpts(opts.PieChart{Radius: []string{"20%", "58%"}, Center: []string{"50%", "52%"}}),
		charts.WithLabelOpts(opts.Label{Show: opts.Bool(true), Formatter: "{b}: {d}%"}))
	return pie
}

// ---------- 工具 ----------

func topBy(stats []*model.FingerprintStat, n int, less func(a, b *model.FingerprintStat) bool) []*model.FingerprintStat {
	cp := sortedCopy(stats, less)
	if len(cp) > n {
		cp = cp[:n]
	}
	return cp
}

// inlineECharts 把 <head> 中引用 CDN 的 <script src="...echarts..."></script>
// 替换为内嵌了完整 ECharts 源码的 <script>，实现离线渲染。
func inlineECharts(head string) string {
	const marker = "echarts"
	// go-echarts 生成的标签形如：
	//   <script src="https://.../echarts.min.js"></script>
	start := strings.Index(head, "<script src=")
	for start >= 0 {
		end := strings.Index(head[start:], "</script>")
		if end < 0 {
			break
		}
		end += start + len("</script>")
		tag := head[start:end]
		if strings.Contains(tag, marker) {
			inline := "<script>\n" + echartsJS + "\n</script>"
			return head[:start] + inline + head[end:]
		}
		next := strings.Index(head[end:], "<script src=")
		if next < 0 {
			break
		}
		start = end + next
	}
	return head
}

// sliceBetween 返回 s 中 open..close 之间的内容（含标签自身之间，不含标签）。
func sliceBetween(s, open, close string) string {
	i := strings.Index(s, open)
	if i < 0 {
		return ""
	}
	i += len(open)
	j := strings.Index(s[i:], close)
	if j < 0 {
		return s[i:]
	}
	return s[i : i+j]
}

// truncateRunes 按 rune 截断到至多 n 个字符，超出时追加省略号，
// 并把换行 / 制表符压成空格，让表格里的展示文本保持单行紧凑。
func truncateRunes(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n]) + "…"
}

func round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }
func round4(f float64) float64 { return float64(int64(f*10000+0.5)) / 10000 }
func fmtf(f float64) string    { return fmt.Sprintf("%.4f", f) }
