package parser

import (
	"bytes"
	"strings"
	"testing"

	"mysql_slow_log_analyze/internal/model"
)

// buildLog 构造一个带文件头的小样本日志。
const sampleLog = `/usr/local/mysql/bin/mysqld, Version: 5.7.37-log (MySQL Community Server (GPL)). started with:
Tcp port: 3306  Unix socket: /tmp/mysql.sock
Time                 Id Command    Argument
# Time: 2023-03-20T09:20:38.516971+08:00
# User@Host: root[root] @  [172.19.199.16]  Id: 258301
# Query_time: 0.002623  Lock_time: 0.000050 Rows_sent: 1  Rows_examined: 2164
use zwfw_lyg;
SET timestamp=1679275238;
select Macaddress from Audit_Znsb_Equipment where WindowGuid='769d2955' and Machinetype='4';
# Time: 2023-03-20T09:20:39.000000+08:00
# User@Host: root[root] @  [172.19.199.17]  Id: 258302
# Query_time: 1.500000  Lock_time: 0.000010 Rows_sent: 10  Rows_examined: 99999
SET timestamp=1679275239;
select a
from b
where c = 1;
`

func collect(t *testing.T, log string) ([]*model.Entry, *Parser) {
	t.Helper()
	p := New(strings.NewReader(log))
	var entries []*model.Entry
	err := p.Each(func(e *model.Entry) {
		// 拷贝一份，避免共享底层数组带来的测试干扰。
		cp := *e
		cp.SQL = append([]byte(nil), e.SQL...)
		entries = append(entries, &cp)
	})
	if err != nil {
		t.Fatalf("Each returned error: %v", err)
	}
	return entries, p
}

func TestParseBasic(t *testing.T) {
	entries, _ := collect(t, sampleLog)
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}

	e0 := entries[0]
	if e0.IP != "172.19.199.16" {
		t.Errorf("entry0 IP = %q, want 172.19.199.16", e0.IP)
	}
	if e0.QueryTime != 0.002623 {
		t.Errorf("entry0 QueryTime = %v, want 0.002623", e0.QueryTime)
	}
	if e0.LockTime != 0.000050 {
		t.Errorf("entry0 LockTime = %v, want 0.00005", e0.LockTime)
	}
	if e0.RowsSent != 1 {
		t.Errorf("entry0 RowsSent = %d, want 1", e0.RowsSent)
	}
	if e0.RowsExamined != 2164 {
		t.Errorf("entry0 RowsExamined = %d, want 2164", e0.RowsExamined)
	}
	if e0.DB != "zwfw_lyg" {
		t.Errorf("entry0 DB = %q, want zwfw_lyg", e0.DB)
	}
	if !bytes.Contains(e0.SQL, []byte("Audit_Znsb_Equipment")) {
		t.Errorf("entry0 SQL missing table name: %q", e0.SQL)
	}
}

// TestUseDBCarriesForward 验证 use db 状态跨记录传递：第二条无 use 语句，
// 应继承第一条的库名。
func TestUseDBCarriesForward(t *testing.T) {
	entries, _ := collect(t, sampleLog)
	if entries[1].DB != "zwfw_lyg" {
		t.Errorf("entry1 DB = %q, want inherited zwfw_lyg", entries[1].DB)
	}
}

// TestMultiLineSQL 验证多行 SQL 被完整累积到下一个 # Time 边界。
func TestMultiLineSQL(t *testing.T) {
	entries, _ := collect(t, sampleLog)
	sql := string(entries[1].SQL)
	if !strings.Contains(sql, "select a") || !strings.Contains(sql, "from b") || !strings.Contains(sql, "where c = 1") {
		t.Errorf("entry1 multi-line SQL not fully captured: %q", sql)
	}
}

// TestBinaryBlob 验证含非 UTF-8 字节和内嵌换行的 _binary blob 不会导致崩溃，
// 且记录边界仍由下一个 # Time 正确切分。
func TestBinaryBlob(t *testing.T) {
	var buf bytes.Buffer
	buf.WriteString("# Time: 2023-03-20T09:20:38.516971+08:00\n")
	buf.WriteString("# User@Host: root[root] @  [10.0.0.1]  Id: 1\n")
	buf.WriteString("# Query_time: 0.5  Lock_time: 0.0 Rows_sent: 1  Rows_examined: 5\n")
	buf.WriteString("SET timestamp=1679275238;\n")
	buf.WriteString("select Count(*) from t where g=_binary'")
	buf.Write([]byte{0xac, 0xed, 0x00, 0x05, '\n', 0x73, 0x72}) // 非 UTF-8 + 内嵌换行
	buf.WriteString("' AND x IS NOT NULL;\n")
	buf.WriteString("# Time: 2023-03-20T09:20:40.000000+08:00\n")
	buf.WriteString("# User@Host: root[root] @  [10.0.0.2]  Id: 2\n")
	buf.WriteString("# Query_time: 0.1  Lock_time: 0.0 Rows_sent: 1  Rows_examined: 1\n")
	buf.WriteString("SET timestamp=1679275240;\n")
	buf.WriteString("select 1;\n")

	entries, p := collect(t, buf.String())
	if p.ParseErrors != 0 {
		t.Errorf("unexpected ParseErrors = %d", p.ParseErrors)
	}
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries across binary blob, got %d", len(entries))
	}
	if !bytes.Contains(entries[0].SQL, []byte{0xac, 0xed}) {
		t.Errorf("binary bytes not preserved in SQL")
	}
	if string(entries[1].SQL) != "select 1;" {
		t.Errorf("entry after blob = %q, want 'select 1;'", entries[1].SQL)
	}
}

// TestHeaderSkipped 验证文件头 3 行不被当作记录。
func TestHeaderSkipped(t *testing.T) {
	entries, _ := collect(t, sampleLog)
	for _, e := range entries {
		if bytes.Contains(e.SQL, []byte("mysqld")) || bytes.Contains(e.SQL, []byte("Tcp port")) {
			t.Errorf("header leaked into SQL: %q", e.SQL)
		}
	}
}
