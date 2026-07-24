// Package model 定义慢日志分析器在各层之间流转的核心数据结构。
package model

import "time"

// Entry 表示一条解析后的慢查询记录。
//
// SQL 字段保持为 []byte，因为原始日志可能包含 _binary'...' 内嵌的
// Java 序列化二进制字节（非 UTF-8）。全程按字节处理，避免在解码时崩溃，
// 只有在最终写出（指纹化 / 样本展示）时才做 ToValidUTF8 清洗。
type Entry struct {
	Time         time.Time // 记录时间（来自 # Time 行，ISO8601 带时区）
	IP           string    // 客户端 IP（来自 # User@Host 行）
	QueryTime    float64   // 执行耗时（秒）
	LockTime     float64   // 锁等待耗时（秒）
	RowsSent     int64     // 返回行数
	RowsExamined int64     // 扫描行数
	DB           string    // 当前数据库（use 语句是跨记录状态，向后传递）
	SQL          []byte    // 原始 SQL 主体，字节安全
}

// FingerprintStat 是按 SQL 指纹聚合后的统计结果，每个指纹一条。
type FingerprintStat struct {
	ID          string // 指纹 ID（percona query.Id，MD5 尾 16 位），聚合 map 的 key
	Fingerprint string // 归一化后的 SQL 模式
	SampleSQL   string // 代表性原始 SQL（取最慢一条，已清洗 + 截断）
	SQLType     string // SELECT/UPDATE/DELETE/INSERT/CALL/OTHER

	Count      int64     // 出现次数
	QueryTimes []float64 // 累积的全部 QueryTime；Finalize 后置 nil 释放内存

	// 以下统计量在 Finalize 后有效
	Min float64 // 最小耗时
	Max float64 // 最大耗时
	Avg float64 // 平均耗时 = Sum/Count
	P50 float64 // 中位数
	P95 float64 // 95 分位
	Sum float64 // 总耗时 = Count×Avg，定位全局瓶颈的关键指标

	SumLock   float64   // 锁等待耗时总和
	MaxLock   float64   // 单条最大锁等待
	AvgLock   float64   // 平均锁等待 = SumLock/Count，Finalize 后有效
	LockTimes []float64 // 累积的全部 LockTime；Finalize 排序取分位后置 nil 释放内存
	P95Lock   float64   // 锁等待 95 分位，反映大部分慢查询实际的等锁时长，Finalize 后有效

	SumRowsExam int64 // 扫描行数总和，用于算平均扫描行数
	SumRowsSent int64 // 返回行数总和，用于算平均返回行数

	FirstSeen time.Time // 首次出现时间
	LastSeen  time.Time // 末次出现时间
}

// AvgLockTime 返回平均锁等待耗时。
func (s *FingerprintStat) AvgLockTime() float64 {
	if s.Count == 0 {
		return 0
	}
	return s.SumLock / float64(s.Count)
}

// AvgRowsExamined 返回平均扫描行数。
func (s *FingerprintStat) AvgRowsExamined() float64 {
	if s.Count == 0 {
		return 0
	}
	return float64(s.SumRowsExam) / float64(s.Count)
}

// AvgRowsSent 返回平均返回行数。
func (s *FingerprintStat) AvgRowsSent() float64 {
	if s.Count == 0 {
		return 0
	}
	return float64(s.SumRowsSent) / float64(s.Count)
}

// ExamRatio 返回扫描放大比 = 平均扫描行数 / 平均返回行数。
// 比值越大越可疑（扫大量行只返回少量行，通常是缺索引）。返回行数为 0 时返回扫描行数本身。
func (s *FingerprintStat) ExamRatio() float64 {
	sent := s.AvgRowsSent()
	if sent == 0 {
		return s.AvgRowsExamined()
	}
	return s.AvgRowsExamined() / sent
}

// HourBucket 是按小时聚合的桶，用于时间趋势图。
type HourBucket struct {
	Count        int64   // 该小时的慢查询数量
	SumQueryTime float64 // 该小时的慢查询总耗时（秒）
}

// IPStat 是按客户端 IP 聚合的统计结果，每个来源 IP 一条。
type IPStat struct {
	IP           string  // 客户端 IP，空 IP 归一为 "(unknown)"
	Count        int64   // 该 IP 的慢查询数量
	SumQueryTime float64 // 该 IP 的慢查询总耗时（秒）
	MaxQueryTime float64 // 该 IP 的单条最大耗时（秒）
	SumLock      float64 // 该 IP 的锁等待耗时合计（秒）

	// prints 在聚合期间累积该 IP 涉及的指纹 ID；Finalize 时转为 DistinctPrints 并置 nil。
	prints map[string]struct{}
	// DistinctPrints 是该 IP 涉及的不同 SQL 指纹数，Finalize 后有效。
	DistinctPrints int
}

// AvgQueryTime 返回该 IP 的平均耗时。
func (s *IPStat) AvgQueryTime() float64 {
	if s.Count == 0 {
		return 0
	}
	return s.SumQueryTime / float64(s.Count)
}

// AddPrint 记录该 IP 涉及到的一个指纹 ID（用于统计 distinct 指纹数）。
func (s *IPStat) AddPrint(id string) {
	if s.prints == nil {
		s.prints = make(map[string]struct{})
	}
	s.prints[id] = struct{}{}
}

// FinalizePrints 把累积的指纹集合落定为计数并释放内存。
func (s *IPStat) FinalizePrints() {
	s.DistinctPrints = len(s.prints)
	s.prints = nil
}

// Summary 是全局汇总信息。
type Summary struct {
	TotalRecords   int64 // 成功解析的记录总数
	ParseErrors    int64 // 解析失败并跳过的记录数
	DistinctPrints int   // 不同指纹的数量

	TimeSpanStart time.Time // 日志覆盖的最早时间
	TimeSpanEnd   time.Time // 日志覆盖的最晚时间

	TotalQueryTime float64 // 所有慢查询的总耗时（秒）
	MaxQueryTime   float64 // 单条最大耗时（秒）

	TotalLockTime float64 // 所有慢查询的锁等待总耗时（秒）
	MaxLockTime   float64 // 单条最大锁等待（秒）

	ByHour map[time.Time]*HourBucket // 小时桶（key 为截断到整点的时间）
	ByType map[string]int64          // 各 SQL 类型的记录数
	ByIP   map[string]*IPStat        // 按客户端 IP 聚合
}

// NewSummary 构造一个已初始化 map 的 Summary。
func NewSummary() *Summary {
	return &Summary{
		ByHour: make(map[time.Time]*HourBucket),
		ByType: make(map[string]int64),
		ByIP:   make(map[string]*IPStat),
	}
}

// AvgQueryTime 返回全局平均耗时。
func (s *Summary) AvgQueryTime() float64 {
	if s.TotalRecords == 0 {
		return 0
	}
	return s.TotalQueryTime / float64(s.TotalRecords)
}
