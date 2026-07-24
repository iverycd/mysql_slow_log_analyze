package report

import (
	"fmt"
	"sort"
	"strings"

	"mysql_slow_log_analyze/internal/model"
)

// buildInsights 根据聚合结果自动生成「引导用户关注哪些维度」的分析结论。
//
// 结论优先级与报告一致：总耗时(Count×Avg) > P95 > Max > 扫描放大比 > 频次。
// 返回若干条 HTML 片段（<li>）。
func buildInsights(stats []*model.FingerprintStat, s *model.Summary) []string {
	var out []string
	if len(stats) == 0 {
		return []string{"未解析到任何慢查询记录。"}
	}

	// 1. 总耗时 Top1 占比。
	bySum := sortedCopy(stats, func(a, b *model.FingerprintStat) bool { return a.Sum > b.Sum })
	top := bySum[0]
	if s.TotalQueryTime > 0 {
		pct := top.Sum / s.TotalQueryTime * 100
		out = append(out, fmt.Sprintf(
			"<b>优先看总耗时</b>：耗时最高的指纹 <code>%s</code>（%s，出现 %s 次，平均 %.4fs）"+
				"独占全局慢查询总耗时的 <b>%.1f%%</b>，总计 %.0fs。优化它的收益最大。",
			shorten(top.Fingerprint, 80), top.SQLType, humanInt(top.Count), top.Avg, pct, top.Sum))
	}

	// 前 5 总耗时累计占比。
	var cum float64
	n := 5
	if len(bySum) < n {
		n = len(bySum)
	}
	for i := 0; i < n; i++ {
		cum += bySum[i].Sum
	}
	if s.TotalQueryTime > 0 {
		out = append(out, fmt.Sprintf(
			"总耗时 <b>Top %d</b> 指纹合计占全局的 <b>%.1f%%</b>——集中优化少数几类 SQL 即可显著降低整体慢查询压力。",
			n, cum/s.TotalQueryTime*100))
	}

	// 2. P95 与 Avg 差距大的长尾抖动（在高频指纹里找）。
	var jitter *model.FingerprintStat
	var jitterRatio float64
	for _, st := range stats {
		if st.Count < 100 || st.Avg <= 0 {
			continue
		}
		r := st.P95 / st.Avg
		if r > jitterRatio {
			jitterRatio = r
			jitter = st
		}
	}
	if jitter != nil && jitterRatio > 2 {
		out = append(out, fmt.Sprintf(
			"<b>关注长尾抖动</b>：指纹 <code>%s</code> 的 P95(%.4fs) 是平均值(%.4fs) 的 <b>%.1f 倍</b>，"+
				"说明存在偶发的显著变慢（锁等待 / 缓存失效 / 资源竞争），值得抓 P95 而非只看均值。",
			shorten(jitter.Fingerprint, 70), jitter.P95, jitter.Avg, jitterRatio))
	}

	// 3. 单条最慢。
	byMax := sortedCopy(stats, func(a, b *model.FingerprintStat) bool { return a.Max > b.Max })
	slowest := byMax[0]
	out = append(out, fmt.Sprintf(
		"<b>单条最慢</b>：指纹 <code>%s</code> 出现过最慢一次 <b>%.3fs</b>（平均仅 %.4fs），属尾延迟风险点。",
		shorten(slowest.Fingerprint, 70), slowest.Max, slowest.Avg))

	// 3.5 锁等待突出（在有一定频次的指纹里找平均锁等待最高者）。
	var lockHot *model.FingerprintStat
	for _, st := range stats {
		if st.Count < 20 {
			continue
		}
		if lockHot == nil || st.AvgLock > lockHot.AvgLock {
			lockHot = st
		}
	}
	if lockHot != nil && (lockHot.AvgLock > 0.1 || lockHot.P95Lock > 0.1 || lockHot.MaxLock > 1) {
		out = append(out, fmt.Sprintf(
			"<b>锁等待突出</b>：指纹 <code>%s</code> 平均锁等待 <b>%.4fs</b>、P95 <b>%.4fs</b>（最大 %.3fs）。"+
				"P95 高说明大部分执行都在等锁（而非个别极端），瓶颈很可能在锁竞争而非 SQL 本身，"+
				"建议检查事务大小、是否存在长事务或热点行锁竞争。",
			shorten(lockHot.Fingerprint, 70), lockHot.AvgLock, lockHot.P95Lock, lockHot.MaxLock))
	}

	// 4. 扫描放大比（缺索引信号），在有一定频次的指纹里找。
	var badIdx *model.FingerprintStat
	for _, st := range stats {
		if st.Count < 50 {
			continue
		}
		if badIdx == nil || st.ExamRatio() > badIdx.ExamRatio() {
			badIdx = st
		}
	}
	if badIdx != nil && badIdx.ExamRatio() > 1000 {
		out = append(out, fmt.Sprintf(
			"<b>疑似缺索引</b>：指纹 <code>%s</code> 平均扫描 %s 行却只返回 %.1f 行（放大比 <b>%.0f×</b>），"+
				"强烈提示缺少合适索引或过滤条件，应优先补索引。",
			shorten(badIdx.Fingerprint, 60), humanFloat(badIdx.AvgRowsExamined()), badIdx.AvgRowsSent(), badIdx.ExamRatio()))
	}

	// 5. 慢查询集中时段。
	if peak, cnt := peakHour(s); cnt > 0 {
		out = append(out, fmt.Sprintf(
			"<b>负载时段</b>：慢查询在 <b>%s</b> 时段最集中（该小时 %s 条），排查时可重点关注这段时间的业务与资源。",
			peak, humanInt(cnt)))
	}

	// 6. 类型分布提示。
	if len(s.ByType) > 0 {
		var maxT string
		var maxC int64
		for t, c := range s.ByType {
			if c > maxC {
				maxC, maxT = c, t
			}
		}
		out = append(out, fmt.Sprintf(
			"SQL 类型以 <b>%s</b> 为主（%s 条，占 %.1f%%）。",
			maxT, humanInt(maxC), float64(maxC)/float64(s.TotalRecords)*100))
	}

	// 7. 来源 IP 集中度：Top1 IP 占全局慢查询数 / 总耗时的比例。
	if top := topIP(s); top != nil && s.TotalRecords > 0 {
		cntPct := float64(top.Count) / float64(s.TotalRecords) * 100
		var timePct float64
		if s.TotalQueryTime > 0 {
			timePct = top.SumQueryTime / s.TotalQueryTime * 100
		}
		out = append(out, fmt.Sprintf(
			"<b>来源 IP 集中度</b>：来源 <code>%s</code> 贡献了 <b>%.1f%%</b> 的慢查询数（%s 条）、"+
				"<b>%.1f%%</b> 的总耗时，可重点排查该来源应用 / 服务的访问模式与连接池配置。",
			top.IP, cntPct, humanInt(top.Count), timePct))
	}

	return out
}

// topIP 返回按总耗时最高的来源 IP，无数据时返回 nil。
func topIP(s *model.Summary) *model.IPStat {
	var top *model.IPStat
	for _, v := range s.ByIP {
		if top == nil || v.SumQueryTime > top.SumQueryTime {
			top = v
		}
	}
	return top
}

func peakHour(s *model.Summary) (string, int64) {
	var peak string
	var max int64
	for h, b := range s.ByHour {
		if b.Count > max {
			max = b.Count
			peak = h.Format("2006-01-02 15:00")
		}
	}
	return peak, max
}

func sortedCopy(stats []*model.FingerprintStat, less func(a, b *model.FingerprintStat) bool) []*model.FingerprintStat {
	cp := make([]*model.FingerprintStat, len(stats))
	copy(cp, stats)
	sort.Slice(cp, func(i, j int) bool { return less(cp[i], cp[j]) })
	return cp
}

func shorten(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func humanInt(n int64) string {
	s := fmt.Sprintf("%d", n)
	// 千分位。
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func humanFloat(f float64) string {
	return humanInt(int64(f + 0.5))
}
