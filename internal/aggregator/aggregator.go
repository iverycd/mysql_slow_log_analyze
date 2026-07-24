// Package aggregator 按 SQL 指纹聚合慢查询记录，计算分位数与全局汇总。
//
// 分位数采用精确法：每指纹累积全部 QueryTime，Finalize 时排序取分位。
// 已确认指纹基数很低（低千级），全量 float64 内存约十几 MB，可接受。
package aggregator

import (
	"sort"
	"time"

	"mysql_slow_log_analyze/internal/fingerprint"
	"mysql_slow_log_analyze/internal/model"
)

// Aggregator 累积记录并产出聚合结果。
type Aggregator struct {
	stats   map[string]*model.FingerprintStat
	summary *model.Summary
}

// New 构造一个 Aggregator。
func New() *Aggregator {
	return &Aggregator{
		stats:   make(map[string]*model.FingerprintStat),
		summary: model.NewSummary(),
	}
}

// Add 处理一条解析后的记录：指纹化并累积到对应分组与全局汇总。
func (a *Aggregator) Add(e *model.Entry) {
	fp := fingerprint.Normalize(e.SQL)

	// 全局汇总。
	s := a.summary
	s.TotalRecords++
	s.TotalQueryTime += e.QueryTime
	if e.QueryTime > s.MaxQueryTime {
		s.MaxQueryTime = e.QueryTime
	}
	s.TotalLockTime += e.LockTime
	if e.LockTime > s.MaxLockTime {
		s.MaxLockTime = e.LockTime
	}
	if !e.Time.IsZero() {
		if s.TimeSpanStart.IsZero() || e.Time.Before(s.TimeSpanStart) {
			s.TimeSpanStart = e.Time
		}
		if e.Time.After(s.TimeSpanEnd) {
			s.TimeSpanEnd = e.Time
		}
		hour := hourOf(e.Time)
		b := s.ByHour[hour]
		if b == nil {
			b = &model.HourBucket{}
			s.ByHour[hour] = b
		}
		b.Count++
		b.SumQueryTime += e.QueryTime
	}
	s.ByType[fp.SQLType]++

	// 按来源 IP 聚合（空 IP 归一为 "(unknown)"）。
	ip := e.IP
	if ip == "" {
		ip = "(unknown)"
	}
	ipst := s.ByIP[ip]
	if ipst == nil {
		ipst = &model.IPStat{IP: ip}
		s.ByIP[ip] = ipst
	}
	ipst.Count++
	ipst.SumQueryTime += e.QueryTime
	ipst.SumLock += e.LockTime
	if e.QueryTime > ipst.MaxQueryTime {
		ipst.MaxQueryTime = e.QueryTime
	}
	ipst.AddPrint(fp.ID)

	// 指纹分组。
	st := a.stats[fp.ID]
	if st == nil {
		st = &model.FingerprintStat{
			ID:          fp.ID,
			Fingerprint: fp.Fingerprint,
			SQLType:     fp.SQLType,
			SampleSQL:   fp.Sample,
			Min:         e.QueryTime,
			Max:         e.QueryTime,
			FirstSeen:   e.Time,
			LastSeen:    e.Time,
		}
		a.stats[fp.ID] = st
	}

	st.Count++
	st.QueryTimes = append(st.QueryTimes, e.QueryTime)
	st.Sum += e.QueryTime
	st.SumRowsExam += e.RowsExamined
	st.SumRowsSent += e.RowsSent
	st.SumLock += e.LockTime
	st.LockTimes = append(st.LockTimes, e.LockTime)
	if e.LockTime > st.MaxLock {
		st.MaxLock = e.LockTime
	}

	if e.QueryTime < st.Min {
		st.Min = e.QueryTime
	}
	// 样本 SQL 取最慢一条（诊断价值最高）。
	if e.QueryTime > st.Max {
		st.Max = e.QueryTime
		st.SampleSQL = fp.Sample
	}
	if !e.Time.IsZero() {
		if st.FirstSeen.IsZero() || e.Time.Before(st.FirstSeen) {
			st.FirstSeen = e.Time
		}
		if e.Time.After(st.LastSeen) {
			st.LastSeen = e.Time
		}
	}
}

// hourOf 把时间截断到整点（保留原时区），作为小时桶的 key。
func hourOf(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), 0, 0, 0, t.Location())
}

// Finalize 计算每个指纹的分位数与平均值，填充 summary.DistinctPrints，
// 并释放每指纹的 QueryTimes 切片。返回聚合结果与全局汇总。
func (a *Aggregator) Finalize() ([]*model.FingerprintStat, *model.Summary) {
	out := make([]*model.FingerprintStat, 0, len(a.stats))
	for _, st := range a.stats {
		sort.Float64s(st.QueryTimes)
		st.P50 = percentile(st.QueryTimes, 0.50)
		st.P95 = percentile(st.QueryTimes, 0.95)
		sort.Float64s(st.LockTimes)
		st.P95Lock = percentile(st.LockTimes, 0.95)
		st.LockTimes = nil // 释放内存
		if st.Count > 0 {
			st.Avg = st.Sum / float64(st.Count)
			st.AvgLock = st.SumLock / float64(st.Count)
		}
		// Min/Max 已在累积时得到，这里用排序结果兜底（防御空值场景）。
		if len(st.QueryTimes) > 0 {
			st.Min = st.QueryTimes[0]
			st.Max = st.QueryTimes[len(st.QueryTimes)-1]
		}
		st.QueryTimes = nil // 释放内存
		out = append(out, st)
	}
	a.summary.DistinctPrints = len(out)
	// 落定每个 IP 涉及的 distinct 指纹数并释放内存。
	for _, ipst := range a.summary.ByIP {
		ipst.FinalizePrints()
	}
	return out, a.summary
}

// percentile 用「最近秩 + 线性插值」计算已排序切片的 q 分位（q∈[0,1]）。
// 空切片返回 0。
func percentile(sorted []float64, q float64) float64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	// 线性插值法（与 numpy 默认一致）：rank = q*(n-1)。
	rank := q * float64(n-1)
	lo := int(rank)
	if lo >= n-1 {
		return sorted[n-1]
	}
	frac := rank - float64(lo)
	return sorted[lo] + frac*(sorted[lo+1]-sorted[lo])
}
