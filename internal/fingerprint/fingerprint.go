// Package fingerprint 对 SQL 做指纹化归一，并提取 SQL 类型与展示样本。
//
// 指纹化直接复用 github.com/percona/go-mysql/query（与 pt-query-digest 同源），
// 它已覆盖：字面量→?、IN(...)→in(?+)、values(?+)、剥离前导 /* */ 注释、
// 小写化、折叠空白、子查询递归等，比自研正则鲁棒。
package fingerprint

import (
	"strings"
	"unicode"

	"github.com/percona/go-mysql/query"
)

// maxSampleLen 是展示样本 SQL 的最大长度（字节），防止超长语句撑爆报告 / Excel 单元格。
const maxSampleLen = 2048

// Result 是一条 SQL 归一化的结果。
type Result struct {
	Fingerprint string // 归一化后的指纹
	ID          string // 指纹 ID（query.Id），聚合 key
	SQLType     string // SELECT/UPDATE/DELETE/INSERT/REPLACE/CALL/OTHER
	Sample      string // 清洗 + 截断后的展示样本
}

// Normalize 对原始 SQL 字节做归一化。
//
// 原始 SQL 可能含非 UTF-8 字节（_binary blob），因此先 ToValidUTF8 清洗，
// 再交给指纹器和样本提取。二进制内容归一后变 ?，不影响指纹质量。
func Normalize(sqlBytes []byte) Result {
	clean := strings.ToValidUTF8(string(sqlBytes), "?")

	fp := query.Fingerprint(clean)
	return Result{
		Fingerprint: fp,
		ID:          query.Id(fp),
		SQLType:     detectType(clean),
		Sample:      sample(clean),
	}
}

// detectType 跳过前导注释和空白后，取首个关键字判定 SQL 类型。
func detectType(sql string) string {
	s := stripLeading(sql)
	// 取第一个单词。
	end := strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || r == '(' || r == '/'
	})
	var word string
	if end < 0 {
		word = s
	} else {
		word = s[:end]
	}
	switch strings.ToUpper(word) {
	case "SELECT":
		return "SELECT"
	case "UPDATE":
		return "UPDATE"
	case "DELETE":
		return "DELETE"
	case "INSERT":
		return "INSERT"
	case "REPLACE":
		return "REPLACE"
	case "CALL":
		return "CALL"
	case "WITH":
		return "SELECT" // CTE 最终多为 SELECT
	default:
		return "OTHER"
	}
}

// stripLeading 去掉前导空白与前导块注释（如 DBeaver 的 /* ApplicationName=... */）。
func stripLeading(s string) string {
	for {
		s = strings.TrimLeftFunc(s, unicode.IsSpace)
		if strings.HasPrefix(s, "/*") {
			if end := strings.Index(s, "*/"); end >= 0 {
				s = s[end+2:]
				continue
			}
		}
		return s
	}
}

// sample 生成用于展示的样本：折叠内部多余空白 + 截断。
func sample(sql string) string {
	s := strings.TrimSpace(sql)
	// 折叠连续空白为单个空格，便于在一行展示。
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > maxSampleLen {
		s = s[:maxSampleLen] + "…(truncated)"
	}
	return s
}
