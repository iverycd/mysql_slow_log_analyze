// Package parser 实现 MySQL 5.7 慢查询日志的字节安全流式解析。
//
// 设计要点：
//   - 用 bufio.Reader.ReadBytes('\n') 逐物理行读取，不用 bufio.Scanner
//     （二进制 blob 的超长行会触发 Scanner 的 token too long）。
//   - 全程按 []byte 处理，不对 SQL 主体做 UTF-8 解码（日志含 _binary'...'
//     内嵌的非 UTF-8 字节）。
//   - 记录的唯一可靠边界是 `# Time:` 行：二进制 blob 可能跨物理行、含换行
//     甚至类似 `;` 的字节，因此不能按空行 / `;` / 固定行数分割。
//   - use db 语句稀疏且有状态，需向后传递 currentDB。
package parser

import (
	"bufio"
	"bytes"
	"io"
	"strconv"
	"time"

	"mysql_slow_log_analyze/internal/model"
)

// timeLayout 是 # Time 行的时间格式：2023-03-20T09:20:38.516971+08:00
const timeLayout = "2006-01-02T15:04:05.999999-07:00"

var (
	prefixTime      = []byte("# Time:")
	prefixUserHost  = []byte("# User@Host:")
	prefixQueryTime = []byte("# Query_time:")
	prefixUse       = []byte("use ")
	prefixSet       = []byte("SET timestamp=")

	// 文件头 3 行的判定前缀（仅在文件开头出现一次，但按前缀判定更稳健）。
	prefixHeaderVer  = []byte("/usr/local/mysql")
	prefixHeaderTcp  = []byte("Tcp port:")
	prefixHeaderTime = []byte("Time ")
)

// Parser 是慢日志流式解析器。
type Parser struct {
	r *bufio.Reader

	current   *model.Entry // 正在累积的记录
	currentDB string       // 跨记录保持的当前数据库
	started   bool         // 是否已遇到第一条 # Time（用于判断是否提交）

	// ParseErrors 记录解析过程中出错并被跳过 / 降级处理的记录数。
	ParseErrors int64
}

// New 构造一个 Parser。缓冲区设为 1MB 起，ReadBytes 本身无长度上限。
func New(r io.Reader) *Parser {
	return &Parser{
		r: bufio.NewReaderSize(r, 1<<20),
	}
}

// Each 流式解析，每解析出一条完整记录就回调 fn。
// fn 返回的 Entry 中 SQL 字段复用内部缓冲，回调内若需长期持有应自行拷贝
// （本项目中下游立即指纹化并提取样本，无需拷贝）。
func (p *Parser) Each(fn func(*model.Entry)) error {
	for {
		line, err := p.r.ReadBytes('\n')
		if len(line) > 0 {
			p.handleLine(trimEOL(line), fn)
		}
		if err != nil {
			if err == io.EOF {
				// 提交最后一条记录。
				p.commit(fn)
				return nil
			}
			return err
		}
	}
}

// handleLine 按前缀分类处理一行（已去掉行尾 \n / \r）。
func (p *Parser) handleLine(line []byte, fn func(*model.Entry)) {
	switch {
	case bytes.HasPrefix(line, prefixTime):
		// 记录硬边界：提交上一条，开启新记录。
		p.commit(fn)
		p.started = true
		p.current = &model.Entry{DB: p.currentDB}
		p.parseTime(line)

	case p.current != nil && bytes.HasPrefix(line, prefixUserHost):
		p.parseUserHost(line)

	case p.current != nil && bytes.HasPrefix(line, prefixQueryTime):
		p.parseQueryTime(line)

	case bytes.HasPrefix(line, prefixUse) && bytes.HasSuffix(line, []byte(";")):
		// use db; —— 更新当前库状态，并写入正在累积的记录。
		db := string(bytes.TrimSpace(line[len(prefixUse) : len(line)-1]))
		p.currentDB = db
		if p.current != nil {
			p.current.DB = db
		}

	case bytes.HasPrefix(line, prefixSet):
		// SET timestamp=...; 忽略，SQL 主体从下一行开始累积。

	case isHeaderLine(line):
		// 文件头行，跳过。

	default:
		// 其它所有行都是 SQL 主体（含多行 SQL、二进制字节）。
		if p.current != nil {
			if len(p.current.SQL) > 0 {
				p.current.SQL = append(p.current.SQL, '\n')
			}
			p.current.SQL = append(p.current.SQL, line...)
		}
	}
}

// commit 提交当前记录给回调。仅在记录至少有 SQL 或时间时提交。
func (p *Parser) commit(fn func(*model.Entry)) {
	if p.current == nil {
		return
	}
	e := p.current
	p.current = nil
	// 去掉 SQL 尾部可能残留的分号与空白，但保留主体（字节安全）。
	e.SQL = bytes.TrimSpace(e.SQL)
	if len(e.SQL) == 0 {
		// 没有 SQL 主体的记录视为解析异常，跳过。
		p.ParseErrors++
		return
	}
	fn(e)
}

func (p *Parser) parseTime(line []byte) {
	v := bytes.TrimSpace(line[len(prefixTime):])
	t, err := time.Parse(timeLayout, string(v))
	if err != nil {
		p.ParseErrors++
		return
	}
	p.current.Time = t
}

// parseUserHost 从 `# User@Host: root[root] @  [172.19.199.16]  Id: 258301`
// 中提取方括号内的 IP。空格不规则，取最后一个 [...] 里的内容（首个 [] 是用户名）。
func (p *Parser) parseUserHost(line []byte) {
	// hostname 字段可能为空（只有 IP 的 []），也可能是主机名。
	// 形如 user[user] @ host [ip]，我们取最后一对方括号里的内容作为 IP。
	last := bytes.LastIndexByte(line, ']')
	if last < 0 {
		return
	}
	open := bytes.LastIndexByte(line[:last], '[')
	if open < 0 {
		return
	}
	p.current.IP = string(bytes.TrimSpace(line[open+1 : last]))
}

// parseQueryTime 从
// `# Query_time: 0.002623  Lock_time: 0.000050 Rows_sent: 1  Rows_examined: 2164`
// 中按键名提取四个字段（空格不规则，用 Fields 分词后按 key: value 配对）。
func (p *Parser) parseQueryTime(line []byte) {
	fields := bytes.Fields(line[1:]) // 去掉开头的 '#'
	for i := 0; i+1 < len(fields); i += 2 {
		key := fields[i]
		val := fields[i+1]
		switch {
		case bytes.Equal(key, []byte("Query_time:")):
			p.current.QueryTime = parseFloat(val)
		case bytes.Equal(key, []byte("Lock_time:")):
			p.current.LockTime = parseFloat(val)
		case bytes.Equal(key, []byte("Rows_sent:")):
			p.current.RowsSent = parseInt(val)
		case bytes.Equal(key, []byte("Rows_examined:")):
			p.current.RowsExamined = parseInt(val)
		}
	}
}

func isHeaderLine(line []byte) bool {
	return bytes.HasPrefix(line, prefixHeaderVer) ||
		bytes.HasPrefix(line, prefixHeaderTcp) ||
		bytes.HasPrefix(line, prefixHeaderTime)
}

// trimEOL 去掉行尾的 \n 和 \r（不影响行内的二进制字节）。
func trimEOL(line []byte) []byte {
	n := len(line)
	if n > 0 && line[n-1] == '\n' {
		n--
	}
	if n > 0 && line[n-1] == '\r' {
		n--
	}
	return line[:n]
}

func parseFloat(b []byte) float64 {
	f, err := strconv.ParseFloat(string(b), 64)
	if err != nil {
		return 0
	}
	return f
}

func parseInt(b []byte) int64 {
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return 0
	}
	return n
}
