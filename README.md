# mysql_slow_log_analyze

解析 MySQL 慢查询日志，按 **SQL 指纹**聚合统计，产出可离线查看的 **HTML 可视化报告**与 **Excel 明细**，帮助快速定位最该优化的语句。

关注优先级：总耗时 > P95 > 单条最慢 > 扫描放大比 > 频次。

## 功能特性

- **SQL 指纹聚合**：将参数不同、结构相同的 SQL 归为同一指纹统一统计。
- **时间段过滤**：`--start` / `--end` 只分析指定时间窗口内的记录（排障常只关心故障时段），报告顶部与终端会标明当前区间。
- **锁等待分析**：解析 `Lock_time` 并按指纹统计平均 / P95 / 最大锁等待，定位可能长时间等待行锁 / 表锁的语句。
- **来源 IP 分组**：按客户端 IP 汇总慢查询数、总 / 平均 / 最大耗时、锁等待合计、涉及指纹数，定位压力来源。
- **HTML 报告**（离线单文件，图表基于 Apache ECharts 内嵌，无需联网）：
  - 汇总卡片：总记录数、指纹数、总 / 平均 / 最大耗时、锁等待总 / 最大、来源 IP 数、时间跨度、解析错误数。
  - 自动分析结论与优化建议，并附「耗时口径说明」框（讲清 `Query_time` 含 `Lock_time`）。
  - Top 20 慢查询明细表格（含平均 / P95 / 最大锁等待列）与来源 IP 汇总表，均支持点击表头升序 / 降序排序（列头带 ▲ / ▼ 方向箭头）。
  - 可视化图表：指纹分布散点图、Top N 总耗时 / 单条最慢 / 平均锁等待 / 扫描放大比横向柱状图、来源 IP 柱状图、按小时的慢查询趋势折线图、SQL 类型分布饼图。图表 tooltip 内可一键复制完整 SQL。
- **Excel 明细**：三个工作表——指纹汇总（含锁等待列）、全局汇总、IP 来源汇总，便于二次筛选与归档。
- **文件名时间戳**：输出文件自动带运行时间戳（形如 `report_20250724_100504.html`），多次分析不同慢日志不会互相覆盖。

## 环境要求

- Go 1.25 及以上（见 `go.mod`）。

## 安装 / 构建

```bash
# 直接运行（推荐，无需预构建）
go run . --input logs/slow.log --outdir out

# 或编译成二进制
go build -o mysql_slow_log_analyze .
./mysql_slow_log_analyze --input logs/slow.log --outdir out
```

## 使用 Makefile 跨平台编译

项目提供 `Makefile`，可一键交叉编译出可在 **Windows / Linux / macOS** 运行的二进制文件（`CGO_ENABLED=0` 静态编译，ECharts 资源已内嵌，产物无外部依赖，开箱即用）。

```bash
# 一键编译全部平台（产物输出到 dist/）
make all

# 或按平台单独编译
make windows      # Windows amd64
make linux        # Linux amd64 + arm64
make darwin       # macOS amd64(Intel) + arm64(Apple Silicon)

# 仅编译当前本机平台（产物 dist/mysql_slow_log_analyze）
make build

# 其他
make test         # 运行测试
make clean        # 清理 dist/
make help         # 查看全部可用命令
```

### 产物对照表

`make all` 会按「系统_架构」分目录生成二进制，各目录内文件名统一为 `mysql_slow_log_analyze`（Windows 带 `.exe`）：

| 平台 | 架构 | 产物路径 |
| --- | --- | --- |
| Windows | amd64 | `dist/windows_amd64/mysql_slow_log_analyze.exe` |
| Linux | amd64 | `dist/linux_amd64/mysql_slow_log_analyze` |
| Linux | arm64 | `dist/linux_arm64/mysql_slow_log_analyze` |
| macOS | amd64（Intel） | `dist/darwin_amd64/mysql_slow_log_analyze` |
| macOS | arm64（Apple Silicon） | `dist/darwin_arm64/mysql_slow_log_analyze` |

### 各平台运行示例

Windows（PowerShell / CMD）：

```powershell
.\dist\windows_amd64\mysql_slow_log_analyze.exe --input logs\slow.log --outdir out
```

Linux / macOS（首次需赋可执行权限）：

```bash
chmod +x dist/linux_amd64/mysql_slow_log_analyze
./dist/linux_amd64/mysql_slow_log_analyze --input logs/slow.log --outdir out
```

> macOS 上运行从网络下载的二进制若被 Gatekeeper 拦截，可执行 `xattr -d com.apple.quarantine <二进制文件>` 后再运行。

## 使用方法

最简用法（使用默认参数，读取 `logs/slow.log`，输出到 `out/`）：

```bash
go run .
```

指定输入日志与输出目录：

```bash
go run . --input /var/lib/mysql/slow.log --outdir ./out --top 20
```

### 命令行参数

| 参数 | 默认值 | 说明 |
| --- | --- | --- |
| `--input` | `logs/slow.log` | 慢查询日志文件路径 |
| `--outdir` | `out` | 输出目录（不存在则自动创建） |
| `--top` | `20` | 各榜单 / 图表展示的 Top N |
| `--html` | `report.html` | HTML 报告文件名（实际输出自动在扩展名前插入时间戳） |
| `--xlsx` | `report.xlsx` | Excel 明细文件名（实际输出自动在扩展名前插入时间戳） |
| `--start` | 空（不限制） | 只分析该时间**起（含）**之后的记录 |
| `--end` | 空（不限制） | 只分析该时间**止（含）**之前的记录 |

> `--start` / `--end` 支持 `"2006-01-02 15:04:05"` 或仅日期 `"2006-01-02"`（当天 0 点）两种格式，可只给一端，含空格时用引号括起来。例如只看某天上午：
>
> ```bash
> go run . --start "2025-07-24 09:00:00" --end "2025-07-24 12:00:00"
> ```

### 输出物

运行后在输出目录（默认 `out/`）生成（文件名自动带运行时间戳，形如下例）：

- `report_20250724_100504.html` —— 可视化分析报告，浏览器直接打开即可（离线可用）。
- `report_20250724_100504.xlsx` —— 慢查询明细（指纹汇总 / 全局汇总 / IP 来源汇总三个工作表）。

同时在终端打印汇总信息、Top N 总耗时榜单与 Top 5 来源 IP 榜单。

## 报告使用小贴士

- **明细表格排序**：点击任意列表头切换升序 / 降序，当前排序列文字变蓝并显示 ▲（升序）/ ▼（降序）箭头，未排序列显示淡色 ⇅ 提示。默认按「总耗时」降序。
- **复制 SQL**：表格内 SQL 文本可直接选中复制；图表 tooltip 内也有「复制 SQL」按钮。
- **散点图**：X 轴为出现次数（对数轴），Y 轴为平均耗时，点越大代表总耗时越高。**右上角的点既频繁又慢，最该优先优化。**
- **耗时口径**：`Query_time`（总耗时）**包含** `Lock_time`（锁等待），`Query_time − Lock_time` 才是语句自身的执行时间。锁等待看三列——平均会被大量“几乎不等锁”的记录摊薄、最大只反映单次极端，**P95 才代表大部分慢查询实际的等锁时长**，判断锁竞争是否普遍时最应看它。
- **小时趋势图**：蓝线是慢查询数量（左轴），红线是总耗时（右轴），两条线**同时抬高**的时段即负载峰值，排障时优先关注。

## 项目结构

```
main.go                     命令行入口：解析参数、串联解析 → 聚合 → 导出
internal/
  parser/                   逐条解析慢查询日志
  fingerprint/              SQL 指纹提取
  aggregator/               按指纹聚合，计算 count/sum/avg/p95/max、锁等待、按 IP 分组等指标
  model/                    数据模型（Entry、FingerprintStat、Summary）
  report/                   生成 HTML 报告（go-echarts 图表 + 自定义模板）
  export/                   生成 Excel 明细
```

## 测试

```bash
go test ./...
```
