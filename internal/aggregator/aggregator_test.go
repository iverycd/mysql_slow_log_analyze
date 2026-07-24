package aggregator

import (
	"math"
	"testing"
	"time"

	"mysql_slow_log_analyze/internal/model"
)

func almostEqual(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

// TestPercentile 用已知数组验证分位数（线性插值，与 numpy 默认一致）。
func TestPercentile(t *testing.T) {
	// 1..10，n=10。
	data := []float64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	cases := []struct {
		q    float64
		want float64
	}{
		{0.0, 1},
		{0.5, 5.5},   // rank=0.5*9=4.5 -> 5 + 0.5*(6-5)=5.5
		{0.95, 9.55}, // rank=0.95*9=8.55 -> 9 + 0.55*(10-9)=9.55
		{1.0, 10},
	}
	for _, c := range cases {
		got := percentile(data, c.q)
		if !almostEqual(got, c.want) {
			t.Errorf("percentile(q=%.2f) = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestPercentileEdgeCases(t *testing.T) {
	if got := percentile(nil, 0.5); got != 0 {
		t.Errorf("percentile(nil) = %v, want 0", got)
	}
	if got := percentile([]float64{42}, 0.95); got != 42 {
		t.Errorf("percentile(single) = %v, want 42", got)
	}
}

// TestAggregateGrouping 验证同形 SQL 聚合到一组，并正确算出统计量。
func TestAggregateGrouping(t *testing.T) {
	base := time.Date(2023, 3, 20, 9, 0, 0, 0, time.UTC)
	a := New()
	// 三条同形 SELECT（不同字面量），QueryTime 1/2/3。
	for i, qt := range []float64{1, 2, 3} {
		a.Add(&model.Entry{
			Time:         base.Add(time.Duration(i) * time.Minute),
			QueryTime:    qt,
			RowsSent:     1,
			RowsExamined: int64(100 * (i + 1)),
			SQL:          []byte("select * from t where id=" + itoa(i)),
		})
	}
	// 一条不同形的 UPDATE。
	a.Add(&model.Entry{
		Time:      base,
		QueryTime: 10,
		SQL:       []byte("update t set a=1 where id=5"),
	})

	stats, summary := a.Finalize()

	if summary.TotalRecords != 4 {
		t.Errorf("TotalRecords = %d, want 4", summary.TotalRecords)
	}
	if summary.DistinctPrints != 2 {
		t.Errorf("DistinctPrints = %d, want 2", summary.DistinctPrints)
	}
	if !almostEqual(summary.MaxQueryTime, 10) {
		t.Errorf("MaxQueryTime = %v, want 10", summary.MaxQueryTime)
	}
	if summary.ByType["SELECT"] != 3 || summary.ByType["UPDATE"] != 1 {
		t.Errorf("ByType = %v, want SELECT:3 UPDATE:1", summary.ByType)
	}

	// 找到 SELECT 组验证统计。
	var sel *model.FingerprintStat
	for _, s := range stats {
		if s.SQLType == "SELECT" {
			sel = s
		}
	}
	if sel == nil {
		t.Fatal("SELECT group not found")
	}
	if sel.Count != 3 {
		t.Errorf("SELECT Count = %d, want 3", sel.Count)
	}
	if !almostEqual(sel.Min, 1) || !almostEqual(sel.Max, 3) || !almostEqual(sel.Avg, 2) {
		t.Errorf("SELECT Min/Max/Avg = %v/%v/%v, want 1/3/2", sel.Min, sel.Max, sel.Avg)
	}
	if !almostEqual(sel.P50, 2) {
		t.Errorf("SELECT P50 = %v, want 2", sel.P50)
	}
	if !almostEqual(sel.Sum, 6) {
		t.Errorf("SELECT Sum = %v, want 6", sel.Sum)
	}
	// AvgRowsExamined = (100+200+300)/3 = 200
	if !almostEqual(sel.AvgRowsExamined(), 200) {
		t.Errorf("AvgRowsExamined = %v, want 200", sel.AvgRowsExamined())
	}
}

// TestHourBucket 验证小时桶聚合。
func TestHourBucket(t *testing.T) {
	a := New()
	h1 := time.Date(2023, 3, 20, 9, 15, 0, 0, time.UTC)
	h1b := time.Date(2023, 3, 20, 9, 45, 0, 0, time.UTC)
	h2 := time.Date(2023, 3, 20, 10, 5, 0, 0, time.UTC)
	a.Add(&model.Entry{Time: h1, QueryTime: 1, SQL: []byte("select 1")})
	a.Add(&model.Entry{Time: h1b, QueryTime: 2, SQL: []byte("select 2")})
	a.Add(&model.Entry{Time: h2, QueryTime: 3, SQL: []byte("select 3")})

	_, summary := a.Finalize()
	if len(summary.ByHour) != 2 {
		t.Fatalf("ByHour buckets = %d, want 2", len(summary.ByHour))
	}
	nineAM := time.Date(2023, 3, 20, 9, 0, 0, 0, time.UTC)
	b := summary.ByHour[nineAM]
	if b == nil || b.Count != 2 || !almostEqual(b.SumQueryTime, 3) {
		t.Errorf("9AM bucket = %+v, want Count:2 Sum:3", b)
	}
}

// TestLockTimeAggregation 验证锁等待在指纹级与全局的累积。
func TestLockTimeAggregation(t *testing.T) {
	base := time.Date(2023, 3, 20, 9, 0, 0, 0, time.UTC)
	a := New()
	for i, lt := range []float64{0.1, 0.3, 0.2} {
		a.Add(&model.Entry{
			Time:      base,
			QueryTime: 1,
			LockTime:  lt,
			SQL:       []byte("select * from t where id=" + itoa(i)),
		})
	}
	stats, summary := a.Finalize()

	// 全局锁等待：总 0.6，最大 0.3。
	if !almostEqual(summary.TotalLockTime, 0.6) {
		t.Errorf("TotalLockTime = %v, want 0.6", summary.TotalLockTime)
	}
	if !almostEqual(summary.MaxLockTime, 0.3) {
		t.Errorf("MaxLockTime = %v, want 0.3", summary.MaxLockTime)
	}
	// 指纹级：SumLock=0.6, MaxLock=0.3, AvgLock=0.2。
	if len(stats) != 1 {
		t.Fatalf("stats len = %d, want 1", len(stats))
	}
	st := stats[0]
	if !almostEqual(st.SumLock, 0.6) || !almostEqual(st.MaxLock, 0.3) || !almostEqual(st.AvgLock, 0.2) {
		t.Errorf("SumLock/MaxLock/AvgLock = %v/%v/%v, want 0.6/0.3/0.2", st.SumLock, st.MaxLock, st.AvgLock)
	}
	if !almostEqual(st.AvgLockTime(), 0.2) {
		t.Errorf("AvgLockTime() = %v, want 0.2", st.AvgLockTime())
	}
	// P95 锁等待：排序 [0.1,0.2,0.3]，线性插值 rank=0.95*2=1.9 → 0.2+0.9*(0.3-0.2)=0.29。
	if !almostEqual(st.P95Lock, 0.29) {
		t.Errorf("P95Lock = %v, want 0.29", st.P95Lock)
	}
}

// TestIPAggregation 验证按 IP 分组：计数、总耗时、锁等待、distinct 指纹数，空 IP 归一。
func TestIPAggregation(t *testing.T) {
	base := time.Date(2023, 3, 20, 9, 0, 0, 0, time.UTC)
	a := New()
	// IP a：两条不同形 SQL（2 个指纹）。
	a.Add(&model.Entry{Time: base, IP: "10.0.0.1", QueryTime: 1, LockTime: 0.1, SQL: []byte("select 1")})
	a.Add(&model.Entry{Time: base, IP: "10.0.0.1", QueryTime: 2, LockTime: 0.2, SQL: []byte("update t set a=1")})
	// IP b：一条。
	a.Add(&model.Entry{Time: base, IP: "10.0.0.2", QueryTime: 5, LockTime: 0.5, SQL: []byte("select 2")})
	// 空 IP：归入 "(unknown)"。
	a.Add(&model.Entry{Time: base, IP: "", QueryTime: 3, SQL: []byte("select 3")})

	_, summary := a.Finalize()

	if len(summary.ByIP) != 3 {
		t.Fatalf("ByIP len = %d, want 3 (含 unknown)", len(summary.ByIP))
	}
	ip1 := summary.ByIP["10.0.0.1"]
	if ip1 == nil || ip1.Count != 2 {
		t.Fatalf("IP 10.0.0.1 = %+v, want Count 2", ip1)
	}
	if !almostEqual(ip1.SumQueryTime, 3) || !almostEqual(ip1.MaxQueryTime, 2) || !almostEqual(ip1.SumLock, 0.3) {
		t.Errorf("IP1 sum/max/lock = %v/%v/%v, want 3/2/0.3", ip1.SumQueryTime, ip1.MaxQueryTime, ip1.SumLock)
	}
	if ip1.DistinctPrints != 2 {
		t.Errorf("IP1 DistinctPrints = %d, want 2", ip1.DistinctPrints)
	}
	if !almostEqual(ip1.AvgQueryTime(), 1.5) {
		t.Errorf("IP1 AvgQueryTime = %v, want 1.5", ip1.AvgQueryTime())
	}
	if summary.ByIP["(unknown)"] == nil || summary.ByIP["(unknown)"].Count != 1 {
		t.Errorf("unknown IP bucket = %+v, want Count 1", summary.ByIP["(unknown)"])
	}
}

func itoa(i int) string {
	return string(rune('0' + i))
}
