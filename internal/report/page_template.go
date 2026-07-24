package report

import "html/template"

// pageTmpl 是报告外层模板：汇总卡 + 分析结论 + 内嵌的 go-echarts 图表区。
// Head 注入 echarts 脚本引用；Charts 注入图表 div 与初始化脚本。
var pageTmpl = template.Must(template.New("report").Parse(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>MySQL 慢查询分析报告</title>
{{.Head}}
<style>
  * { box-sizing: border-box; }
  body { margin: 0; background: #f5f6f8; color: #24292f;
         font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif; }
  .wrap { max-width: 1440px; margin: 0 auto; padding: 24px 16px 64px; }
  header { border-bottom: 1px solid #e5e7eb; padding-bottom: 16px; margin-bottom: 24px; text-align: center; }
  header .dept { display: inline-flex; align-items: center; gap: 8px;
                 font-size: 20px; font-weight: 700; color: #4472c4;
                 background: #eef2fb; border: 1px solid #dbe4f7; border-radius: 999px;
                 padding: 10px 26px; margin: 0 auto 14px; letter-spacing: .5px; }
  header .dept::before { content: ""; width: 8px; height: 8px; border-radius: 50%;
                         background: #4472c4; display: inline-block; }
  header h1 { font-size: 24px; margin: 8px 0 4px; }
  header p { color: #57606a; margin: 0; font-size: 14px; }
  header p.time-range { margin-top: 8px; display: inline-block; color: #4472c4; font-weight: 600;
                        background: #eef2fb; border: 1px solid #dbe4f7; border-radius: 6px; padding: 4px 14px; }
  .cards { display: grid; grid-template-columns: repeat(4, 1fr); gap: 14px; margin-bottom: 28px; }
  .card { background: #fff; border: 1px solid #e5e7eb; border-radius: 10px; padding: 16px 18px;
          box-shadow: 0 1px 2px rgba(0,0,0,.04); }
  .card .label { font-size: 13px; color: #6b7280; margin-bottom: 6px; }
  .card .value { font-size: 22px; font-weight: 600; color: #111827; word-break: break-all; }
  .section-title { font-size: 18px; font-weight: 600; margin: 28px 0 12px; padding-left: 10px;
                   border-left: 4px solid #4472c4; }
  .insights { background: #fff; border: 1px solid #e5e7eb; border-radius: 10px; padding: 8px 24px; }
  .insights ul { margin: 12px 0; padding-left: 22px; }
  .insights li { margin: 10px 0; line-height: 1.7; font-size: 14.5px; }
  .insights code { background: #f3f4f6; padding: 1px 6px; border-radius: 4px; font-size: 13px;
                   color: #b91c1c; word-break: break-all; }
  .metric-note { background: #f0f7ff; border: 1px solid #cfe3fb; border-left: 4px solid #4472c4;
                 border-radius: 8px; padding: 12px 18px; margin: 14px 0 4px; color: #24435f;
                 font-size: 14px; line-height: 1.8; }
  .metric-note b { color: #1f3b57; }
  .metric-note code { background: #dcebfb; padding: 1px 6px; border-radius: 4px; font-size: 13px;
                      color: #1d4ed8; }
  .charts .container { display: block !important; margin: 20px 0; }
  .charts .item { margin: 0 auto 8px !important; }
  /* 图表内的 SQL 文本（坐标轴标签、tooltip 文本）禁止选中；tooltip 里的 SQL 通过按钮复制 */
  .charts, .charts * {
    -webkit-user-select: none; -moz-user-select: none; -ms-user-select: none; user-select: none;
  }
  /* tooltip 内的「复制 SQL」按钮 */
  .ds-copy-sql {
    display: inline-block; margin-top: 4px; padding: 5px 14px; min-height: 26px;
    font-size: 12px; font-weight: 600; line-height: 1.4; color: #fff;
    background: #4472c4; border: none; border-radius: 4px; cursor: pointer;
    transition: background .15s ease;
  }
  .ds-copy-sql:hover { background: #375aa6; }
  .ds-copy-sql:active { background: #2f4e91; }
  .table-hint { color: #6b7280; font-size: 13px; margin: 0 0 10px; }
  .table-wrap { background: #fff; border: 1px solid #e5e7eb; border-radius: 10px; overflow: auto; max-height: 640px; }
  table.detail { border-collapse: collapse; width: 100%; font-size: 13px; }
  table.detail thead th { position: sticky; top: 0; z-index: 1; background: #f3f4f6; color: #111827; font-weight: 600; text-align: left; white-space: nowrap; padding: 10px 12px; border-bottom: 2px solid #e5e7eb; cursor: pointer; user-select: none; -webkit-user-select: none; }
  table.detail thead th:hover { background: #e8ebf1; }
  table.detail thead th[aria-sort="ascending"], table.detail thead th[aria-sort="descending"] { color: #4472c4; }
  table.detail thead th .ind { opacity: .35; font-size: 11px; margin-left: 2px; }
  table.detail thead th[aria-sort="ascending"] .ind, table.detail thead th[aria-sort="descending"] .ind { opacity: 1; }
  table.detail td { padding: 8px 12px; border-bottom: 1px solid #f0f1f3; vertical-align: top; }
  table.detail tbody tr:nth-child(even) { background: #fafbfc; }
  table.detail tbody tr:hover { background: #eef2fb; }
  table.detail td.num { text-align: right; font-variant-numeric: tabular-nums; font-family: ui-monospace, Menlo, Consolas, monospace; white-space: nowrap; }
  table.detail td code { background: #f3f4f6; padding: 1px 5px; border-radius: 4px; font-size: 12px; color: #b91c1c; }
  table.detail td.sql { min-width: 320px; max-width: 560px; white-space: pre-wrap; word-break: break-all; font-family: ui-monospace, Menlo, Consolas, monospace; font-size: 12px; color: #24292f; cursor: help; }
  .ds-copy-cell { float: right; margin: 0 0 4px 8px; padding: 2px 10px; font-size: 11px; font-weight: 600;
                  line-height: 1.4; color: #4472c4; background: #eef2fb; border: 1px solid #dbe4f7;
                  border-radius: 4px; cursor: pointer; user-select: none; -webkit-user-select: none;
                  transition: background .15s ease, color .15s ease; }
  .ds-copy-cell:hover { background: #4472c4; color: #fff; }
  .ds-copy-cell:active { background: #375aa6; }
  footer { text-align: center; color: #9ca3af; font-size: 12px; margin-top: 40px; line-height: 1.8; }
  footer .org { color: #4472c4; font-weight: 600; }
  @media (max-width: 900px) { .cards { grid-template-columns: repeat(2, 1fr); } }
</style>
</head>
<body>
<div class="wrap">
  <header>
    <div class="dept">基础设施研发部 · 数据库性能分析</div>
    <h1>MySQL 慢查询分析报告</h1>
    <p>对慢查询日志按 SQL 指纹聚合，定位最该优化的语句。关注优先级：总耗时 &gt; P95 &gt; 单条最慢 &gt; 扫描放大比 &gt; 频次。</p>
    {{if .TimeRange}}<p class="time-range">分析时间区间：{{.TimeRange}}</p>{{end}}
  </header>

  <div class="cards">
    {{range .Cards}}
    <div class="card"><div class="label">{{.Label}}</div><div class="value">{{.Value}}</div></div>
    {{end}}
  </div>

  <div class="section-title">分析结论与优化建议</div>
  <div class="insights">
    <ul>
      {{range .Insights}}<li>{{.}}</li>{{end}}
    </ul>
  </div>

  <div class="metric-note">
    <b>关于耗时口径</b>：报告中的 <code>Query_time</code>（总耗时）= 语句真正执行耗时 + <code>Lock_time</code>（锁等待）。
    也就是说 <b><code>Query_time − Lock_time</code> 才是语句自身的执行时间</b>。
    若某语句 <code>Query_time</code> 高、<code>Lock_time</code> 也高，瓶颈更可能在锁竞争（长事务 / 热点行锁）而非 SQL 本身；
    反之锁等待很小，则应从执行计划与索引入手优化。表中「平均 / P95 / 最大锁等待」即对应各语句的 <code>Lock_time</code> 分布。
  </div>

  <div class="section-title">Top 20 慢查询明细（默认按总耗时降序）</div>
  <div class="table-hint">点击任意列表头切换升序 / 降序；表格内 SQL 文本可直接选中复制。</div>
  <div class="table-wrap">
    <table class="detail" id="detailTable">
      <thead>
        <tr>
          <th data-key="rank" data-type="num" aria-sort="none" scope="col">#<span class="ind"></span></th>
          <th data-key="id" data-type="str" aria-sort="none" scope="col">指纹ID<span class="ind"></span></th>
          <th data-key="type" data-type="str" aria-sort="none" scope="col">类型<span class="ind"></span></th>
          <th data-key="count" data-type="num" aria-sort="none" scope="col">次数<span class="ind"></span></th>
          <th data-key="sum" data-type="num" aria-sort="descending" scope="col">总耗时(s)<span class="ind"></span></th>
          <th data-key="min" data-type="num" aria-sort="none" scope="col">Min(s)<span class="ind"></span></th>
          <th data-key="max" data-type="num" aria-sort="none" scope="col">Max(s)<span class="ind"></span></th>
          <th data-key="avg" data-type="num" aria-sort="none" scope="col">Avg(s)<span class="ind"></span></th>
          <th data-key="p95" data-type="num" aria-sort="none" scope="col">P95(s)<span class="ind"></span></th>
          <th data-key="avglock" data-type="num" aria-sort="none" scope="col">平均锁等待(s)<span class="ind"></span></th>
          <th data-key="p95lock" data-type="num" aria-sort="none" scope="col">P95锁等待(s)<span class="ind"></span></th>
          <th data-key="maxlock" data-type="num" aria-sort="none" scope="col">最大锁等待(s)<span class="ind"></span></th>
          <th data-key="examined" data-type="num" aria-sort="none" scope="col">平均扫描行<span class="ind"></span></th>
          <th data-key="sent" data-type="num" aria-sort="none" scope="col">平均返回行<span class="ind"></span></th>
          <th data-key="first" data-type="str" aria-sort="none" scope="col">首次<span class="ind"></span></th>
          <th data-key="last" data-type="str" aria-sort="none" scope="col">末次<span class="ind"></span></th>
          <th data-key="sql" data-type="str" aria-sort="none" scope="col">样本SQL<span class="ind"></span></th>
        </tr>
      </thead>
      <tbody>
        {{range .Table}}
        <tr>
          <td data-v="{{.Rank}}">{{.Rank}}</td>
          <td data-v="{{.ID}}"><code>{{.ID}}</code></td>
          <td data-v="{{.SQLType}}">{{.SQLType}}</td>
          <td data-v="{{.Count}}" class="num">{{.Count}}</td>
          <td data-v="{{.Sum}}" class="num">{{printf "%.2f" .Sum}}</td>
          <td data-v="{{.Min}}" class="num">{{printf "%.4f" .Min}}</td>
          <td data-v="{{.Max}}" class="num">{{printf "%.4f" .Max}}</td>
          <td data-v="{{.Avg}}" class="num">{{printf "%.4f" .Avg}}</td>
          <td data-v="{{.P95}}" class="num">{{printf "%.4f" .P95}}</td>
          <td data-v="{{.AvgLock}}" class="num">{{printf "%.4f" .AvgLock}}</td>
          <td data-v="{{.P95Lock}}" class="num">{{printf "%.4f" .P95Lock}}</td>
          <td data-v="{{.MaxLock}}" class="num">{{printf "%.4f" .MaxLock}}</td>
          <td data-v="{{.AvgRowsExamined}}" class="num">{{printf "%.2f" .AvgRowsExamined}}</td>
          <td data-v="{{.AvgRowsSent}}" class="num">{{printf "%.2f" .AvgRowsSent}}</td>
          <td data-v="{{.FirstSeen}}">{{.FirstSeen}}</td>
          <td data-v="{{.LastSeen}}">{{.LastSeen}}</td>
          <td data-v="{{.SampleSQL}}" class="sql" title="{{.SampleSQL}}"><button type="button" class="ds-copy-cell" onclick="__copyCell(this)" aria-label="复制完整 SQL">复制</button><span class="sql-full" hidden>{{.SampleSQL}}</span>{{.SampleSQLShort}}</td>
        </tr>
        {{end}}
      </tbody>
    </table>
  </div>

  {{if .IPRows}}
  <div class="section-title">来源 IP 汇总（默认按总耗时降序）</div>
  <div class="table-hint">按客户端 IP 分组的慢查询统计，定位压力来源。点击表头切换升序 / 降序。</div>
  <div class="table-wrap">
    <table class="detail" id="ipTable">
      <thead>
        <tr>
          <th data-key="rank" data-type="num" aria-sort="none" scope="col">#<span class="ind"></span></th>
          <th data-key="ip" data-type="str" aria-sort="none" scope="col">来源 IP<span class="ind"></span></th>
          <th data-key="count" data-type="num" aria-sort="none" scope="col">慢查询数<span class="ind"></span></th>
          <th data-key="sum" data-type="num" aria-sort="descending" scope="col">总耗时(s)<span class="ind"></span></th>
          <th data-key="avg" data-type="num" aria-sort="none" scope="col">平均耗时(s)<span class="ind"></span></th>
          <th data-key="max" data-type="num" aria-sort="none" scope="col">最大耗时(s)<span class="ind"></span></th>
          <th data-key="lock" data-type="num" aria-sort="none" scope="col">锁等待合计(s)<span class="ind"></span></th>
          <th data-key="prints" data-type="num" aria-sort="none" scope="col">涉及指纹数<span class="ind"></span></th>
        </tr>
      </thead>
      <tbody>
        {{range .IPRows}}
        <tr>
          <td data-v="{{.Rank}}">{{.Rank}}</td>
          <td data-v="{{.IP}}"><code>{{.IP}}</code></td>
          <td data-v="{{.Count}}" class="num">{{.Count}}</td>
          <td data-v="{{.Sum}}" class="num">{{printf "%.2f" .Sum}}</td>
          <td data-v="{{.Avg}}" class="num">{{printf "%.4f" .Avg}}</td>
          <td data-v="{{.Max}}" class="num">{{printf "%.4f" .Max}}</td>
          <td data-v="{{.Lock}}" class="num">{{printf "%.2f" .Lock}}</td>
          <td data-v="{{.DistinctPrints}}" class="num">{{.DistinctPrints}}</td>
        </tr>
        {{end}}
      </tbody>
    </table>
  </div>
  {{end}}

  <div class="section-title">可视化图表</div>
  <div class="charts">
    {{.Charts}}
  </div>

  <footer>
    本报告由 <span class="org">基础设施研发部</span> 产出<br>
    Generated by mysql_slow_log_analyze · 图表基于 Apache ECharts（离线内嵌）
  </footer>
</div>
<script>
// __copySQL 供散点图 tooltip 内的「复制 SQL」按钮调用。
// 从按钮 data-sql（encodeURIComponent 编码）还原完整 SQL 并写入剪贴板，
// 成功后短暂显示「已复制」反馈。file:// 或不支持 clipboard API 时降级用
// textarea + execCommand，保证本地打开的报告也能复制。
function __copySQL(btn) {
  var sql = "";
  try { sql = decodeURIComponent(btn.getAttribute("data-sql") || ""); } catch (e) { sql = btn.getAttribute("data-sql") || ""; }
  __copyText(sql, btn, "已复制", "复制 SQL");
}

// __copyCell 复制明细表格 SQL 单元格里的完整 SQL（存于同格的 .sql-full 元素，
// 展示文本已截断，故不能直接取单元格文本）。复用 __copyText 的剪贴板降级逻辑。
function __copyCell(btn) {
  var cell = btn.closest("td");
  var full = cell ? cell.querySelector(".sql-full") : null;
  var sql = full ? full.textContent : "";
  __copyText(sql, btn, "已复制", "复制");
}

// __copyText 把 text 写入剪贴板，成功后把 btn 文案短暂切换为 okLabel 再复原为 label。
// 优先用 clipboard API，file:// 或不支持时降级到 textarea + execCommand。
function __copyText(text, btn, okLabel, label) {
  var done = function () {
    if (!btn) return;
    btn.textContent = okLabel;
    setTimeout(function () { btn.textContent = label; }, 1200);
  };
  var fallback = function () {
    var ta = document.createElement("textarea");
    ta.value = text;
    ta.style.position = "fixed";
    ta.style.opacity = "0";
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand("copy"); } catch (e) {}
    document.body.removeChild(ta);
    done();
  };
  if (navigator.clipboard && navigator.clipboard.writeText) {
    navigator.clipboard.writeText(text).then(done, fallback);
  } else {
    fallback();
  }
}

// 明细表格：点击表头切换升序 / 降序。数值列按 data-v 数值比较，其余按字符串比较。
// 泛化为按 table id 初始化，供明细表与来源 IP 表复用。
function __initSortable(tableId) {
  var table = document.getElementById(tableId);
  if (!table) return;
  var ths = table.tHead.rows[0].cells;
  var tbody = table.tBodies[0];
  // 根据每列的 aria-sort 刷新表头箭头：升序 ▲、降序 ▼、未排序 ⇅（淡显，见 .ind 样式）。
  function updateIndicators() {
    for (var k = 0; k < ths.length; k++) {
      var ind = ths[k].querySelector(".ind");
      if (!ind) continue;
      var s = ths[k].getAttribute("aria-sort");
      ind.textContent = s === "ascending" ? "▲" : (s === "descending" ? "▼" : "⇅");
    }
  }
  updateIndicators();
  for (var i = 0; i < ths.length; i++) {
    (function (th, idx) {
      th.addEventListener("click", function () {
        var dir = th.getAttribute("aria-sort") === "ascending" ? "descending" : "ascending";
        for (var k = 0; k < ths.length; k++) { ths[k].setAttribute("aria-sort", "none"); }
        th.setAttribute("aria-sort", dir);
        updateIndicators();
        var isNum = th.getAttribute("data-type") === "num";
        var rows = Array.prototype.slice.call(tbody.rows);
        rows.sort(function (a, b) {
          var av = a.cells[idx].getAttribute("data-v") || "";
          var bv = b.cells[idx].getAttribute("data-v") || "";
          var r = isNum ? (parseFloat(av) - parseFloat(bv)) : (av < bv ? -1 : (av > bv ? 1 : 0));
          return dir === "ascending" ? r : -r;
        });
        for (var j = 0; j < rows.length; j++) { tbody.appendChild(rows[j]); }
      });
    })(ths[i], i);
  }
}
__initSortable("detailTable");
__initSortable("ipTable");
</script>
</body>
</html>`))
