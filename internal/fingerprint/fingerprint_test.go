package fingerprint

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSameShapeSameID 验证：仅字面量不同的同形 SQL 归并到同一指纹 ID。
func TestSameShapeSameID(t *testing.T) {
	cases := [][2]string{
		{
			`select Macaddress from Equipment where WindowGuid='769d2955' and Machinetype='4'`,
			`select Macaddress from Equipment where WindowGuid='abc-123-xyz' and Machinetype='9'`,
		},
		{
			`select * from t where id in (1,2,3)`,
			`select * from t where id in (7,8,9,10,11)`,
		},
		{
			`select * from t where name='连云港市东海县'`,
			`select * from t where name='南京市玄武区'`,
		},
		{
			`select * from t where d='2023-03-20 09:20:41'`,
			`select * from t where d='2024-01-01 00:00:00'`,
		},
	}
	for i, c := range cases {
		a := Normalize([]byte(c[0]))
		b := Normalize([]byte(c[1]))
		if a.ID != b.ID {
			t.Errorf("case %d: expected same ID, got %q vs %q\n  fpA=%s\n  fpB=%s",
				i, a.ID, b.ID, a.Fingerprint, b.Fingerprint)
		}
	}
}

// TestDBeaverPrefixStripped 验证：带 DBeaver 前导注释的查询与不带的归并到一起。
func TestDBeaverPrefixStripped(t *testing.T) {
	withComment := Normalize([]byte(`/* ApplicationName=DBeaver 1.4.9 - Metadata */ SELECT * FROM t WHERE id=5`))
	plain := Normalize([]byte(`SELECT * FROM t WHERE id=9`))
	if withComment.ID != plain.ID {
		t.Errorf("DBeaver-prefixed query should share fingerprint with plain query\n  with=%s\n  plain=%s",
			withComment.Fingerprint, plain.Fingerprint)
	}
	if withComment.SQLType != "SELECT" {
		t.Errorf("SQLType with leading comment = %q, want SELECT", withComment.SQLType)
	}
}

// TestBinaryBlobNormalizes 验证：含非 UTF-8 字节的 blob 能被安全归一，不 panic。
func TestBinaryBlobNormalizes(t *testing.T) {
	raw := []byte("select Count(*) from t where g=_binary'")
	raw = append(raw, 0xac, 0xed, 0x00, 0x05, 0x73, 0x72) // 非 UTF-8
	raw = append(raw, []byte("' AND x IS NOT NULL")...)

	r := Normalize(raw) // 不应 panic
	if r.ID == "" || r.Fingerprint == "" {
		t.Errorf("empty fingerprint for binary blob query")
	}
	if r.SQLType != "SELECT" {
		t.Errorf("SQLType = %q, want SELECT", r.SQLType)
	}
	// 样本应为合法 UTF-8（Normalize 内部已 ToValidUTF8 清洗）。
	if !utf8.ValidString(r.Sample) {
		t.Errorf("sample contains invalid UTF-8 bytes: %q", r.Sample)
	}
}

// TestDetectType 覆盖各类型判定。
func TestDetectType(t *testing.T) {
	cases := map[string]string{
		`SELECT 1`:                                 "SELECT",
		`  update t set a=1 where id=2`:            "UPDATE",
		`DELETE FROM t WHERE id=1`:                 "DELETE",
		`insert into t values (1,2)`:               "INSERT",
		`CALL ASP_Report_ProjectByUser(1,2)`:       "CALL",
		`replace into t values (1)`:                "REPLACE",
		`/* c */ select * from t`:                  "SELECT",
		`WITH cte AS (select 1) select * from cte`: "SELECT",
		`commit`: "OTHER",
	}
	for sql, want := range cases {
		got := Normalize([]byte(sql)).SQLType
		if got != want {
			t.Errorf("detectType(%q) = %q, want %q", sql, got, want)
		}
	}
}

// TestSampleTruncation 验证超长样本被截断。
func TestSampleTruncation(t *testing.T) {
	long := "select * from t where x in (" + strings.Repeat("1,", 3000) + "1)"
	r := Normalize([]byte(long))
	if len(r.Sample) > maxSampleLen+len("…(truncated)") {
		t.Errorf("sample not truncated, len=%d", len(r.Sample))
	}
}
