<div align="center">

<img src="work/assets/icon.png" width="128" height="128" alt="OpenBar 应用图标">

# OpenBar

**替代 TradingView 最好的开源原生桌面看图软件（Windows / macOS）**

[English](README.md) · **简体中文** · [中文官网](https://margbug01.github.io/OpenBar/zh.html) · [English Site](https://margbug01.github.io/OpenBar/) · [下载最新版](https://github.com/margbug01/OpenBar/releases/latest) · [更新记录](CHANGELOG.md)

[![Windows 10 / 11](https://img.shields.io/badge/Windows-10%20%2F%2011-23272e?style=flat-square&logo=windows&logoColor=white)](https://github.com/margbug01/OpenBar/releases/latest)
[![macOS 12+ Apple Silicon](https://img.shields.io/badge/macOS-12%2B%20Apple%20Silicon-23272e?style=flat-square&logo=apple&logoColor=white)](https://github.com/margbug01/OpenBar/releases/latest)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-23272e?style=flat-square&logo=go&logoColor=white)](https://go.dev/)
[![UI MyGo](https://img.shields.io/badge/UI-MyGo-15624a?style=flat-square)](https://github.com/egoist/mygo)
[![License MIT](https://img.shields.io/badge/license-MIT-15624a?style=flat-square)](LICENSE)
[![Listed on Awesome MyGo](https://awesomemygo.dev/badge.svg)](https://awesomemygo.dev/apps/candle)

<img src="docs/screenshots/hero.webp" width="900" alt="OpenBar v0.10.0 浅色与深色界面：BTC/USDT K 线主图、MA、成交量与 MACD 副图、价格警报、K 线回放与右侧自选栏">

</div>

> **OpenBar**（0.6.1 及以前曾叫 Candle）是面向 Windows 10/11 与 macOS 12+（Apple 芯片）的开源原生桌面看图软件，采用 Go + MyGo 直接编译。无需 Electron / WebView 网页壳、免登录账号、免付费订阅，公开行情免交易所 API Key，在单个轻量安装包（macOS DMG 5.5 MB / Windows ZIP 7.2 MB）里提供 8 种图表类型（含平均 K 线、砖形图与基线图）、38 个内置指标与策略（含 VPVR、SMC、K 线形态、RSI 背离与线性回归通道）、Pine Script v5/v6 指标与 `strategy()` 策略回测、17 种画线工具（含锚定 VWAP 与盈亏比）、多品种百分比对比叠加、41 种多图布局、后台桌面价格警报、支持模拟下单的 K 线回放、自选技术扫描器、加密货币实时 L2 盘口深度、交易笔记、一键导出 CSV 与按需开启的本机 AI/Agent HTTP 接口。

## 目录

- [为什么 OpenBar 是替代 TradingView 最好的桌面看图软件](#为什么-openbar-是替代-tradingview-最好的桌面看图软件)
- [支持哪些市场与数据源](#支持哪些市场与数据源)
- [核心看盘能力](#核心看盘能力)
- [OpenBar 与 TradingView 桌面版对比](#openbar-与-tradingview-桌面版对比)
- [界面截图](#界面截图)
- [下载安装与快速开始](#下载安装与快速开始)
- [快捷键与常用操作](#快捷键与常用操作)
- [内置指标公式与 Pine Script 支持](#内置指标公式与-pine-script-支持)
- [已知边界与限制](#已知边界与限制)
- [常见问题](#常见问题)
- [构建、开发与发版](#构建开发与发版)
- [致谢与许可证](#致谢与许可证)

---

## 为什么 OpenBar 是替代 TradingView 最好的桌面看图软件

市面上多数所谓 TradingView 替代工具，要么用 Electron 套一层笨重的网页，要么把多图布局、多指标、日内回放、多条警报锁进按月收费墙，要么完全不支持 Pine Script。**OpenBar** 直接在原生桌面层把这些痛点一次解决：

- **核心看图能力零付费墙**：41 种多图布局（2–8 图）、8 种图表类型（K 线、空心 K 线、平均 K 线、砖形图、美国线、折线、面积、基线）、无限同屏指标（38 个内置指标与策略，含 VPVR）、12 个完整周期（`1m` 到 `1M`）外加任意自定义周期（`6m`、`90m`、`2D`…）、多品种百分比对比叠加、带模拟下单的 K 线回放、Pine `strategy()` 回测、技术扫描器、实时 L2 盘口深度与后台桌面价格警报全部按 MIT 协议开源免费。
- **真正原生编译的速度**：Go + MyGo 直接渲染，无浏览器内存占用。离屏基准测试中，3000 根 K 线同时开启 28 个内置指标，全量计算约 9 毫秒，实时行情推送增量重算约 5 微秒。
- **TradingView 操作习惯 + Pine Script v5/v6**：平移缩放、多图十字线同步、锚定 VWAP、多空盈亏比算仓、五色彩旗自选、自定义清单、<kbd>⌘K</kbd> 全局搜索、Shift 拖拽测量尺与对象树对标 TradingView，并支持从剪贴板直接导入 TradingView 的 Pine Script 指标与策略。
- **轻量、安静、数据完全本地**：macOS DMG 5.5 MB，Windows ZIP 7.2 MB，免账号、免交易所 API Key、无遥测，支持 Ed25519 签名校验的二进制增量更新（每次升级约 1.3–1.6 MB），并内置按需开启的 `127.0.0.1` 本机回环 HTTP 接口供本地脚本与 AI 助手调用。

---

## 支持哪些市场与数据源

OpenBar 在同一个全局搜索框（<kbd>⌘K</kbd> 或直接打字）和自选栏中整合了 **10 大类全球市场**，支持代码、英文名、汉字与拼音首字母（如 `ywd` 英伟达、`pg` 苹果、`nz` 纳指、`oymy` 欧元美元）即时搜索：

| 市场分类 | 代码写法示例 | 公开数据源 | 延迟与特性说明 |
|---|---|---|---|
| **加密货币现货** | `BTCUSDT`、`BYBIT:ETHUSDT`、`MEXC:SOLUSDT` | Binance (`data-api.binance.vision`) / Bybit v5 / MEXC | 实时 WebSocket，含 1300+ 币安现货，可自定义日线/涨跌起点 |
| **USDT 永续合约** | `BTCUSDT.P`、`BYBIT:BTCUSDT.P`、`MEXC:ETHUSDT.P` | Binance (`fapi.binance.com`) / Bybit / MEXC | 实时推送，图例显示标记价、资金费率与下次结算倒计时（大陆需代理） |
| **CME 期货** | `CME:NQ`、`CME:MNQ`、`CME:ES`、`CME:MES`、`CME:MGC`、`CME:MCL`、`CME:SI` | Yahoo Finance 公开接口 | 交易所真实成交价，晚 10 分钟，支持 **ETH 全时段 / RTH 常规时段**切换 |
| **国内期货** | `SHFE:au`、`DCE:i`、`CZCE:SA`、`CFFEX:IF`、`INE:sc`、`GFEX:si`；具体合约如 `SHFE:au2606` | 信易科技天勤行情（DIFF 协议） | 实时，六家交易所 77 个品种，按品种区分夜盘；需要一个免费的快期账号，在「设置 › 数据源」里填写 |
| **外汇（18 对）** | `FX:EURUSD`、`FX:USDJPY`、`FX:USDCNH` | Yahoo Finance（主要/交叉/人民币货币对） | 按伦敦 0 点切日，小时线拼日线（730 天），无成交量柱 |
| **美股与 ETF** | `US:NVDA`、`US:AAPL`、`US:QQQ` | Nasdaq 本机全量清单 + Yahoo Finance | 盘中价格，本机秒出结果，内置 90+ 常用中文名与公开公司图标 |
| **沪深 A 股与指数** | `SSE:600795`、`SSE:000001`、`SZSE:399006` | **东方财富优先 + 腾讯行情自动兜底** | 国内直连、前复权，报价与 K 线分域限流冷却，东财拒连自动切换腾讯 |
| **港股与指数** | `HKEX:00700`、`HKEX:HSI`、`HKEX:HSTECH` | **东方财富优先 + 腾讯行情自动兜底** | 国内直连、前复权，小时线按港交所开盘时段对齐 |
| **韩股与 VIX** | `KRX:000660`、`CBOE:VIX` | Yahoo Finance | KOSPI 主板晚 20 分钟，Cboe VIX 晚 15 分钟 |
| **日股与日经 225** | `TSE:7203`、`TSE:130A`、`TVC:NI225` | Yahoo Finance + 东方财富搜索 | 东京证券交易所晚 20 分钟，日经 225 晚 30 分钟；可用中文名（`丰田`）或代码（`7203`）搜索 |

<details>
<summary>展开查看各数据源细节、代理规则与缓存目录</summary>

- **Binance 现货**：`data-api.binance.vision` 与 `data-stream.binance.vision`，无需 API Key，币种图标来自 `www.binance.com` / `bin.bnbstatic.com` 并本地缓存。
- **币安永续、Bybit、MEXC、Yahoo（期货/外汇/美股/韩股/日股/VIX）**：在中国大陆访问需开启系统代理（Windows「设置 › 网络和 Internet › 代理」、macOS「系统设置 › 网络 › 代理」或 `HTTPS_PROXY` / `HTTP_PROXY` 环境变量）。OpenBar 会自动重读系统代理，无需重启。
- **美股与中文名**：美股代码清单每周从 `www.nasdaqtrader.com` 缓存到本机；其他美股、A 股与港股中文名按需查询 `searchapi.eastmoney.com`（国内直连）；美股图标来自 Financial Modeling Prep 公开 logo 并缓存一次。
- **A 股与港股双源机制**：优先使用东方财富（`push2his.eastmoney.com` K 线与 `push2.eastmoney.com` 报价），两台服务器独立限流冷却；当东财拒连、报错或进入冷却期时，OpenBar 自动无缝切换到腾讯行情（`web.ifzq.gtimg.cn` / `ifzq.gtimg.cn` / `qt.gtimg.cn`），保证 K 线、实时轮询、报价和品种信息不断档。东财恢复后自动回切。
- **国内期货**：OpenBar 像天勤 TqSdk 一样，用你自己的免费[快期账号](https://www.shinnytech.com/register-intro/)登录信易科技的行情（「设置 › 数据源」）。`SHFE:au` 跟着主力合约换月（`KQ.m@SHFE.au`），`SHFE:au2606` 是具体合约；郑商所合约写 `SR605` 或 `SR2605` 都行。账号和密码原样存在 `settings.json` 里。
- **配置与缓存位置**：
  - 设置、自选、画线、警报与布局：Windows `%APPDATA%\OpenBar\settings.json`，macOS `~/Library/Application Support/OpenBar/settings.json`。
  - 图标与清单缓存：Windows `%LOCALAPPDATA%\OpenBar`，macOS `~/Library/Caches/OpenBar`。

</details>

---

## 核心看盘能力

### 1. 8 种图表类型、12 周期、多品种对比与分时图
- **8 种图表类型**：顶栏与设置支持切换 K 线、空心 K 线、平均 K 线（Heikin Ashi）、砖形图（Renko，支持自动 ATR(14) 与自定义砖块大小，成交量守恒）、美国线、折线、面积与基线图（Baseline）。
- **全套 12 个周期加自定义周期**：`1m`、`3m`、`5m`、`15m`、`30m`、`1h`、`2h`、`4h`、`12h`、`1d`、`1w`、`1M`，顶栏收成一个周期下拉，「常用」置顶、点星加减。在图上直接打数字或 `3h`、`2D`、`2W`、`3M`，像 TradingView 一样任意周期都能切（分钟 1–1440、小时 1–24、日 1–365、周 1–52、月 1–12），菜单里没有的回车后自动加进菜单，点 × 删除；0 开头、5 位以上或超过 1440 的数字（如 `6007`）自动转品种搜索。
- **多品种归一化百分比对比叠加**：在主图上叠加一个或多个来自全部 10 类市场的品种，从当前可见第一根 K 线归一化为百分比涨跌幅；支持实时推送、向左翻页自动回补历史，清空对比后自动恢复原价格坐标。
- **小窗口不挤**：窗口变窄时顶栏按实际宽度依次收起按钮文字、「实时」字样、撤销重做、期货 ETH/RTH 中未选的那个和品种名后半截，中间始终留出能拖动窗口的空白。
- **界面整体缩放、CSV 导出与快捷底栏**：支持 <kbd>⌘=</kbd>、<kbd>⌘-</kbd>、<kbd>⌘0</kbd>、「显示」菜单与设置弹窗实时缩放整窗；底栏提供 `1天 5天 1个月 3个月 6个月 YTD 1年 全部` 区间预设、转到日期（<kbd>Alt+G</kbd>）与快捷时区时钟；顶栏支持画线撤销/重做、一键 **2 倍清晰度 PNG 截图**（复制到剪贴板或另存）与一键导出 **OHLCV CSV**。
- **同花顺风格多日分时图**：日线上双击 K 线所在列（设置里可改为单击）弹出当天分时图，带十字光标、均价线、昨收基准、左右价格/涨跌幅双轴，<kbd>PageUp</kbd>/<kbd>PageDown</kbd> 切日期，滚轮可拼接最多 10 天分时。可见范围高低点默认直接标注在对应 K 线旁。

### 2. 自选栏、技术扫描器、实时 L2 盘口深度与全局搜索
- **可调宽自选栏与底部详情卡片**：默认宽度 380px 并支持拖拽拉宽（280–640px），也可切换至图表下方多列铺排或一键隐藏；支持 4 列点击排序（自选/最新价/涨跌/涨跌%）、千分位报价、点选一行按 <kbd>Delete</kbd> 或右键移出自选（悬停不遮挡数字）、22px 大图标、CME/沪深/港股角标与延迟 `D` 标识；A 股/港股中文名两行排布不截断；底部集成可折叠、可调高的标的详情卡片。
- **五色彩旗、自定义清单与全局搜索**：支持红/蓝/绿/橙/紫五色彩旗标记与顶部过滤；可复制默认列表、创建多套自定义自选清单与分区并跨区拖拽排序；支持 <kbd>Space</kbd>/<kbd>↓</kbd> 与 <kbd>Shift+Space</kbd>/<kbd>↑</kbd> 快速顺序切标；点击左上角品种名、按 <kbd>⌘K</kbd> 或在图表区直接打字母即可唤出全局搜索。
- **自选列表技术扫描器**（<kbd>Alt+S</kbd> 或「工具」菜单）：在选定周期上并行计算当前自选全部品种的 Wilder RSI(14)、MACD(12,26,9) 柱与交叉、EMA(20/50) 趋势、相对放量（RVOL）、布林带(20,2) %B 与综合评级，支持筛选、列排序与点击切图。
- **加密货币实时 L2 盘口深度**（<kbd>Alt+D</kbd> 或「工具」菜单）：支持 Binance 现货/永续与 Bybit 现货/永续，侧栏实时展示十档盘口、买卖盘差、买卖失衡比例与累计深度曲线，点击任意挂单价可一键创建价格警报。

### 3. 38 个内置指标与策略、Pine Script v5/v6 与策略回测
- **38 个按 TradingView 口径校验的内置项**：包含 8 个原生 Go 指标（MA、EMA、BOLL、MACD、RSI、KDJ、VOL 与可视范围成交量分布 **VPVR**，标出 POC、70% 价值区 VAH/VAL、涨跌量拆分与价格轴标签）和 30 个内置 Pine 脚本（覆盖均线、通道、趋势、震荡、波动、成交量，新增**聪明钱结构 SMC**、**K 线形态识别**、**RSI 背离**、**线性回归通道**含 R² 读数，以及 3 个内置策略）。支持叠加多个同类型指标与模板保存/追加。
- **Pine Script v5/v6 与 `strategy()` 回测引擎**：支持从剪贴板导入、在自带高亮编辑器中编写，或将 `.pine` 文件放入本机 `indicators/` 文件夹实现每 1.5 秒热重载。按 <kbd>Alt+B</kbd> 打开**策略回测报告**：无未来函数（下根开盘成交）、O(1) 增量实时 tick 快照、按加仓 ID 独立平仓、双区权益与回撤曲线、点击成交明细跳转对应 K 线，内置双均线交叉策略与超级趋势策略。

### 4. 17 种画线工具、锚定 VWAP、测量尺与对象树
- **完整画线与样式弹窗**：趋势线、射线、水平线、水平射线、垂直线、平行通道、8 控点矩形、斐波那契回撤（每档可开关/改色/反转）、**锚定 VWAP（AVWAP）**（可拖拽锚点、±Nσ 标准差通道与右侧价格轴标签）、价格区间、文字、向上/向下箭头、带指引线标注气泡、自由画笔，以及**多头/空头盈亏比**（按账户资金和风险比例自动算开仓数量与目标/止损盈亏）。所有画线锚点按时间戳保存，跨周期自动对齐，支持悬停直接拖端点、刚画完即拖不误触发设置、磁吸、常用工具栏置顶与「存为默认」。放置锚点或拖动控点时，按住 macOS 的 ⌘ 或 Windows 的 Ctrl 可临时切换磁吸。
- **测量尺与对象树**：左栏尺子图标或光标模式下 <kbd>Shift</kbd>+点击/拖拽即刻测量涨跌幅、K 线数、时长与累计成交量；左栏集成「保持绘图模式」「锁定全部画线」与**对象树**（<kbd>Alt+O</kbd> 或右键打开，在一个弹窗里集中控制当前图表的指标、画线顺序/显隐/锁定与警报）。

### 5. 后台桌面价格警报与 41 种多图布局
- **价格警报**：在价格轴悬浮点 `⊕`、右键图表价位、点击盘口深度挂单价或按 <kbd>Alt+A</kbd> 创建穿过/上穿/下穿警报；图表显示琥珀色虚线与铃铛价签，即使切换到其他品种，已设警报的标的也会在后台持续监控，触发时推送系统原生桌面通知。
- **41 种多图布局**：支持 2 到 8 图自由网格、拖拽分屏、单图最大化、十字线/时间/品种/周期同步，以及多套命名布局一键保存与覆盖，同品种同周期多窗共享数据不重复请求。

### 6. K 线回放模拟下单、交易笔记与本机 AI/Agent HTTP 接口
- **交互式 K 线回放与模拟下单**：点击顶栏「回放」进入蓝线选点预览（未来 K 线半透明淡化），点击任意历史 K 线切入复盘。底部浮动控制条支持「切到此处」、退一步、播放/暂停、步进（<kbd>Shift+→</kbd>）、`0.5x`–`10x` 倍速，以及买入/卖出/平仓模拟下单，图上同步绘制持仓线与成交标记，并可查看权益曲线与成交明细报告。回放期间实时到达的新 K 线静默并入隐藏全量历史且不误触发警报。
- **按品种保存的交易笔记**（<kbd>Alt+N</kbd> 或「工具」菜单）：记录带时间戳、当前价格与周期的交易笔记，按品种持久保存。
- **本机 AI/Agent HTTP JSON 接口**：默认关闭，在「设置 › 数据源」按需开启，仅监听 `127.0.0.1` 本机回环（默认端口 `19836`，拒绝带跨站 `Origin` 与非回环 `Host` 头的请求）。本地脚本或 AI 助手可调用 `GET /api/state`、`GET /api/bars`、`GET /api/export.csv`、`GET /api/snapshot.png`，以及 `POST /api/chart`、`POST /api/alert`、`POST /api/drawing` 和 `GET`/`POST /api/notes`。

---

### 7. Binance、OKX、Bitget 账户查询与交易

打开 **工具 › 交易所 API**，填写交易所 API Key 和 Secret。OKX、Bitget 还需要 API Passphrase。保存前选择现货或 USDT 永续，以及实盘或模拟环境。

可以为同一交易所保存多个命名 API 账户。选中已保存的账户，点击 **设为默认交易账户**。配置多个账户时，图表交易只使用明确选中的默认账户。

**工具 › 真实交易** 位于模拟交易上方，打开图表上的真实交易栏。未配置默认账户时会提示前往设置。交易栏提供市价/限价、数量、止盈止损、买入/卖出和统计入口；每次提交前显示账户、交易对及委托参数供核对。图表显示交易所返回的持仓、未实现盈亏、挂单和保护价位，支持平仓及修改止盈止损。账户状态通过定时 REST 查询更新，并显示刷新状态。真实交易统计包括余额、当前持仓、盈亏和订单记录；模拟交易统计也显示当前持仓。

Binance 永续入场单的保护单在成交后另行提交。待保护记录保存在本机，界面区分等待成交、保护生效和需要核对的状态。OKX、Bitget 使用交易所支持的入场附带止盈止损。现货下单不提供合约持仓盈亏，不能将资产余额当作持仓成本。

- 查询余额、当前委托、近期历史订单与永续持仓。
- 下市价单或限价单、撤单、平掉选定的永续持仓，并提交持仓止盈止损单。
- 填写交易所原生交易对代码。Binance、Bitget 使用 `BTCUSDT`，OKX 现货使用 `BTC-USDT`，永续使用 `BTC-USDT-SWAP`。OKX 永续数量单位是张；Bitget 现货市价买入选择计价币数量时按计价币金额下单。
- 先启用本次会话交易，再核对并确认每笔操作；可在 **设置 › 交易** 按操作关闭确认。网络请求失败时成交状态可能未知，应先刷新订单再决定是否重下。

密钥单独保存在 `settings.json` 同目录下的 `trading/accounts.json`。支持 POSIX 权限的系统上，目录权限为 `0700`，文件权限为 `0600`。该文件明文存储密钥，不参与 OpenBar 的配置导出与同步。账户数据按需刷新，未接入私有账户 WebSocket。交易窗口的交易对独立于图表品种。

交易所负责校验价格档位、数量精度、最小金额、API 权限与账户模式。API 需要具备相应的读取和交易权限。模拟环境使用独立的模拟 API 密钥。Bitget 支持经典账户 v2 与 UTA v3 统一交易账户，配置时须选择 API 密钥所属的账户类型。止盈止损分别提交为交易所订单，应核对每笔结果，并按需要撤销剩余保护单。

## OpenBar 与 TradingView 桌面版对比

| 对比维度 | OpenBar（v0.20.0） | TradingView 桌面版（免费档） |
|---|---|---|
| **底层架构与体积** | Go + MyGo 原生编译（DMG 5.5 MB / ZIP 7.2 MB） | Electron / Chromium 封装，体积与内存占用较大 |
| **账号与订阅费用** | MIT 开源免费，看图免登录、免 API Key、无广告 | 需注册账号，多项核心功能需按月付费订阅 |
| **多图布局与同屏指标** | 41 种布局（最多 8 图）、38 个内置项与指标数无付费限制 | 免费档限制单图与同屏指标数量 |
| **图表类型、VPVR 与对比** | 8 种图表（含平均 K 线、砖形图、基线）、VPVR（POC/VAH/VAL）、锚定 VWAP 与多品种百分比对比 | 砖形图、成交量分布（VPVR）等高级功能需付费档位 |
| **Pine Script 与策略回测** | 支持 Pine v5/v6 指标与 `strategy()` 回测（`Alt+B`），本机文件夹热加载 | 完整官方 Pine Script、跨品种 `request.security` 与云端社区脚本库 |
| **K 线回放、模拟下单与警报** | 全周期免费本地回放、回放模拟下单与后台桌面通知警报 | 日内回放与多条云端警报需付费档位 |
| **技术扫描器与 L2 盘口** | 自选并行技术扫描器（`Alt+S`）与 Binance/Bybit 实时 L2 深度（`Alt+D`） | 网页版带扫描器；Level 2 深度需付费行情或券商接入 |
| **本地接口、CSV 导出与笔记** | 按需开启的 `127.0.0.1` Agent HTTP 接口、一键 CSV 导出与交易笔记（`Alt+N`） | 导出 CSV 需付费档位；无本地 Agent HTTP 接口 |
| **多市场与 A 股/港股稳定性** | 10 类市场，含国内期货与日股，A 股/港股支持东财+腾讯双源自动兜底 | 全球交易所更全，支持购买交易所官方实时数据 |
| **实盘下单与云端同步** | 支持 Binance、OKX、Bitget 现货及永续交易，API 密钥保存在本机；图表配置支持通过同步文件夹跨设备同步 | 支持券商直连实盘下单与多设备云端同步 |

---

## 界面截图

<table>
  <tr>
    <td width="50%"><img src="docs/screenshots/indicators-dark.webp" alt="OpenBar 深色模式：BOLL、RSI 与 KDJ 多窗格指标联动"></td>
    <td width="50%"><img src="docs/screenshots/drawings-light.webp" alt="OpenBar 浅色模式：趋势射线、支撑线与多头盈亏比仓位计算"></td>
  </tr>
  <tr>
    <td width="50%"><img src="docs/screenshots/settings-light.webp" alt="OpenBar 图表与坐标设置弹窗"></td>
    <td width="50%"><img src="docs/screenshots/indicators-list-dark.webp" alt="OpenBar 指标搜索、Pine Script 导入与模板管理"></td>
  </tr>
</table>

---

## 下载安装与快速开始

到 [GitHub Releases](https://github.com/margbug01/OpenBar/releases/latest) 下载最新版本（`v0.20.0`）：

- **macOS 12 及以上（Apple 芯片）**：下载 `OpenBar-v0.20.0-macos-arm64.dmg`，将 `OpenBar.app` 拖进「应用程序」再打开。
- **Windows 10 / 11（x64）**：下载 `OpenBar-v0.20.0-windows-x64.zip`，解压到有写入权限的文件夹（如桌面或 `D:\OpenBar`，勿放 `Program Files` 以免影响自动更新），双击 `OpenBar.exe` 即可运行。
- **界面语言与自动更新**：默认随系统语言自动切换简体中文或 English（「设置 › 版面 › 语言」可手动改）。软件启动及每 12 小时自动检查 GitHub 新版，支持在「设置 › 关于」一键校验签名并增量更新重启。

### 从源码编译

需要 [Go](https://go.dev/dl/)（低于 1.27.3 会自动拉取对应工具链）：

```sh
git clone https://github.com/margbug01/OpenBar
cd OpenBar/work
go test ./...

# Windows (x64)
go build -trimpath -ldflags="-H windowsgui -s -w" -o ../outputs/OpenBar.exe .

# macOS (Apple Silicon)
go run github.com/egoist/mygo/cmd/mygo@v0.11.1 build -skip-dmg
```

macOS 去掉 `-skip-dmg` 会一并打包 DMG；未配 Apple 开发者证书时使用 ad-hoc 签名，本机可直接运行。

---

## 快捷键与常用操作

| 分类 | 操作 / 快捷键 | 作用 |
|---|---|---|
| **图表导航** | 拖动图表 / 滚轮 | 平移时间 / 以鼠标所在 K 线为中心缩放全部窗格 |
| **坐标缩放** | 价格轴滚轮或上下拖 / 双击价格轴 | 手动缩放价格轴 / 恢复自动缩放 |
| **回最新与分时** | 双击空白处 / 日线上双击 K 线列 | 回到最新 K 线 / 打开当天分时图（分时图内 <kbd>PageUp</kbd>/<kbd>PageDown</kbd> 换日期、滚轮最多连看 10 天） |
| **周期与日期** | 数字键 <kbd>1</kbd>–<kbd>9</kbd> / <kbd>Alt+G</kbd> | 快速切换 K 线周期，菜单里没有的（如 `6`、`90`、`2D`）回车后加进周期菜单；0 开头、5 位以上或超过 1440 的数字转品种搜索 / 转到指定日期；底栏支持区间预设与时区切换 |
| **界面缩放** | <kbd>⌘=</kbd> / <kbd>⌘-</kbd> / <kbd>⌘0</kbd> | 放大、缩小、重置整个应用界面缩放（Windows / macOS 均支持，也可在设置里调整） |
| **搜索与自选** | <kbd>⌘K</kbd> / 点品种名 / 直接打字 | 打开全局品种搜索弹窗；<kbd>Space</kbd>/<kbd>↓</kbd>/<kbd>↑</kbd> 在自选里顺序切标 |
| **自选栏布局** | 拖自选栏左沿 / 顶栏自选按钮 | 调整自选栏宽度 / 切换右侧、图表下方多列或隐藏；点行左侧彩旗丝带打标并筛选 |
| **画线与编辑** | 顶栏「画图」/ 双击画线 / <kbd>Esc</kbd> | 展开或收起左栏 / 打开画线设置 / 退出工具与取消选中；支持 <kbd>⌘Z</kbd>/<kbd>⇧⌘Z</kbd>、<kbd>⌘C</kbd>/<kbd>⌘V</kbd>、<kbd>Delete</kbd> |
| **测量与对象树** | <kbd>Shift</kbd>+点击或拖拽 / <kbd>Alt+O</kbd> | 临时测量涨跌幅、K 线数、时长与成交量 / 打开对象树统一管理指标、画线与警报 |
| **警报与回放** | <kbd>Alt+A</kbd> / 价格轴悬浮 `⊕` / 顶栏「回放」 | 添加与管理价格警报 / 选点切入 K 线回放与模拟下单（<kbd>Shift+→</kbd> 步进） |
| **回测与扫描** | <kbd>Alt+B</kbd> / <kbd>Alt+S</kbd> | 打开策略回测报告（权益、回撤、成交明细）/ 打开自选技术扫描器 |
| **盘口与笔记** | <kbd>Alt+D</kbd> / <kbd>Alt+N</kbd> | 展开或收起实时 L2 盘口深度（币安与 Bybit，点价设警报）/ 打开按品种保存的交易笔记 |
| **多图与期货** | 顶栏布局按钮 / 顶栏 `ETH` `RTH` / <kbd>⌘,</kbd> | 切换 1–8 图布局与同步、保存布局 / 切换期货全时段与常规时段 / 打开设置 |

---

## 内置指标公式与 Pine Script 支持

<details>
<summary>展开查看 38 个内置指标与策略的默认参数与算法口径</summary>

其中 8 个指标以 Go 原生实现：

| 指标 | 默认参数 | 算法 |
|---|---|---|
| MA | 5 | 源（默认收盘价）的简单平均 |
| EMA | 12 | α = 2/(n+1)，第一个值是前 n 根的 SMA |
| BOLL | 20, 2 | 中轨 = SMA(20)；上下轨 = 中轨 ± 2 × 总体标准差 |
| MACD | 12, 26, 9 | DIF = EMA(12) − EMA(26)；DEA = EMA(DIF, 9)；柱 = DIF − DEA |
| RSI | 14 | 涨幅、跌幅各做 Wilder 平滑（RMA，α = 1/n，首值是 SMA） |
| KDJ | 9, 3, 3 | RSV 是收盘价在 9 根最高最低之间的位置；K、D 从 0 起逐级平滑（同 TradingView 社区脚本）；J = 3K − 2D |
| VOL | 20 | 成交量和它的 20 根均量 |
| AMO | 20 | 成交额，按成交量 × 典型价 (高+低+收)/3 估算，和它的 20 根均线 |
| VPVR | 24 行、70% 价值区、30% 宽 | 可视范围成交量分布：按价位分桶统计涨跌量，标出 POC 与 VAH/VAL 价值区 |

MA、EMA、BOLL、MACD、RSI 支持换源（开、高、低、收、hl2、hlc3、ohlc4），MA、EMA、BOLL 支持偏移。其余 30 个内置项（27 个指标与 3 个策略）以 Pine Script 实现（源码位于 `work/indicators`），默认值与 TradingView 一致：

| 分组 | 指标 / 策略 |
|---|---|
| 均线 | WMA（9）、HMA（9）、VWMA（20） |
| 通道 | 肯特纳通道 KC（20, 2, ATR 10）、唐奇安通道 DC（20）、线性回归通道 LinReg（100, 2σ，含 R² 读数） |
| 趋势 | 一目均衡表（9, 26, 52, 26）、SAR（0.02, 0.02, 0.2）、SuperTrend（10, 3）、DMI（14, 14）、Aroon（14）、Pivots HL 枢轴高低点（10, 10，标价格） |
| 震荡 | StochRSI（3, 3, 14, 14）、CCI（20）、WR（14）、ROC（9）、TRIX（18）、BIAS（6, 12, 24）、RSI 背离（14, 5/5 枢轴，常规与可选隐藏背离） |
| 波动 | ATR（14，RMA） |
| 成交量 | VWAP（按交易日重算，可开标准差带）、OBV、MFI（14）、CMF（20） |
| 形态 | 聪明钱结构 SMC（摆动 5，BOS/CHoCH、FVG、订单块 OB）、K 线形态识别（吞没、锤子/流星、启明星/黄昏星、十字星）、缠论（K 线包含处理、分型、笔（合并后至少隔 4 根）、简化线段、中枢、三类买卖点，7 个警报条件） |
| 策略 | 双均线交叉策略（9/21）、超级趋势策略（10, 3） |

VWAP、`timeframe.change("D")` 等按交易日计算的规则：加密货币按 UTC 0 点切日（与 TradingView 一致），美股/A 股/港股按开盘时间，CME 期货按纽约 18:00。

</details>

### 自定义 Pine Script 指标目录与能力边界

指标文件夹位于设置旁（Windows `%APPDATA%\OpenBar\indicators`，macOS `~/Library/Application Support/OpenBar/indicators`），一个 `.pine` 文件即一个独立指标或策略：

- **热加载与 AI 友好**：OpenBar 每 1.5 秒监听一次指标文件夹，新增或修改 `.pine` 自动生效并带语法检查；目录内附带 `README.md` 与 `_status.json`，方便让 Coding Agent 直接生成并校验自定义指标与策略。
- **已支持语法**：`indicator` / `study`、`strategy()`（`strategy.entry`、`strategy.close`、`strategy.close_all`、`strategy.exit`、`strategy.cancel`、`strategy.cancel_all`、仓位/手续费/滑点/按加仓 ID 独立平仓及 `strategy.*` 绩效变量）、`input.*`、`var`、`:=`、`if` / `for` / `while` / `switch`、自定义函数、自定义类型（`type`）与方法（`method`）、`x[n]`、`ta.*`、`math.*`、`color.*`、`plot`、`hline`、`fill`、`bgcolor`、`plotshape`、`plotchar`、`plotarrow`、数组（`array.*`）、`label`、`line`、`box`（`new`、`delete`、`copy`、`get_*`、`set_*`、延伸、箭头、对齐、`max_*_count`）、`linefill`、`chart.point`，以及本品种更大周期的 `request.security`（支持 lookahead、gaps 和多值元组）。
- **暂不支持**：跨品种或比图表更小周期的 `request.security`、`map` / `matrix`、字符串数组、`enum`；`table`、`polyline` 会跳过并提示。

---

## 已知边界与限制

- **交易范围**：交易窗口支持 Binance、OKX、Bitget 现货及 USDT 永续账户，其余行情源仅用于看图。K 线回放模拟下单与 Pine 策略回测仍为本地模拟。
- **部分市场覆盖与延迟**：未接入北交所、韩国 KOSDAQ、币安交割/币本位合约以及 Bybit/MEXC 的 USDC 永续；CME 期货晚 10 分钟、韩股与日股晚 20 分钟、VIX 晚 15 分钟、日经 225 晚 30 分钟，Yahoo 的日股分钟线从 9:00 开盘后几分钟才开始；外汇来自 Yahoo 公开源，无成交量，周日开盘头几小时缺失，日线最多回看 730 天。
- **A 股 / 港股分钟历史上限**：东方财富分钟线约 1.5 个月（1m 仅当日）；触发腾讯兜底时 5m/15m 最多 320 根、1h 最多 400 根、1m 最多 800 根、港股分钟线最多 5 个交易日。
- **平台范围**：macOS 预编译包当前仅支持 Apple Silicon（arm64），未打包 Intel x64。

---

## 常见问题

<details>
<summary><b>指标数值和国内软件或别的平台略有差异？</b></summary>

EMA、RSI、MACD 均为递推计算，开头几十根受起点影响，往左多加载历史后会迅速收敛。KDJ 的差异来自起点定义：同花顺/通达信的 K、D 从 50 起算，TradingView 社区脚本与 OpenBar 从 0 起算，数根之后会收拢一致。

</details>

<details>
<summary><b>K 线一直加载不出来怎么办？</b></summary>

先确认浏览器能访问 `https://data-api.binance.vision/api/v3/ping`。若访问受限，请开启代理软件的「系统代理」后重试；OpenBar 会自动重读系统代理（Windows 每次连接都读，macOS 最多隔 3 秒），无需重启。当前不支持 PAC 脚本；SOCKS 代理仅 macOS 支持。A 股与港股国内直连且自带腾讯兜底。

</details>

<details>
<summary><b>切换品种时报「请求太频繁 / Too many visits」，IP 会被交易所封吗？</b></summary>

切一次品种，OpenBar 只发 2–3 个 REST 请求（品种信息、K 线，永续多一个资金费率）加一条 WebSocket，远低于交易所的上限（币安每个 IP 每分钟 6000 权重，Bybit 每个 IP 每 5 秒 600 次）。交易所一旦回「太频繁」（HTTP 429/418，Bybit 的 10006、10018 或 403 access too frequent），OpenBar 会按它要求的时间停止向这个交易所发请求，至少 1 分钟，Bybit 的 403 是 10 分钟，期间图上直接提示，不会越问越多把 IP 问封。Bybit 的 Too many visits 也可能来自它整体繁忙，并不是这台电脑问多了，等一会儿就好。

</details>

<details>
<summary><b>期货为什么晚 10 分钟？ETH 和 RTH 有什么区别？</b></summary>

CME 实时行情需要交易所付费授权，公开免费源（Yahoo、TradingView 免费版）均延迟 10 分钟，OpenBar 采用 Yahoo 返回的交易所真实成交价（精确落到最小跳动，如 NQ 0.25）。看期货时顶栏可切 **ETH**（电子盘全时段，纽约 18:00–次日 17:00）和 **RTH**（常规时段，纽约 9:30–16:15，只影响日内周期）。

</details>

<details>
<summary><b>期货、美股的历史能往前拖多远？</b></summary>

取决于 Yahoo 返回上限：1m 最近 30 天，5m/15m 最近 60 天，1h/4h 最近 730 天，日线/周线/月线全量（外汇日线由小时线合成，730 天）。RTH 的 1h/4h 由半小时线拼出，最多 60 天。

</details>

<details>
<summary><b>交易日分隔线与「一天的起点」怎么设置？</b></summary>

在「设置 › 版面 › 交易日分隔线」可开关并调整颜色、线型与线宽。期货（纽约 18:00）、美股（纽约 9:30）、外汇（伦敦 0:00）按各自交易时段画线；OANDA 和 biquote 的贵金属、指数 CFD、美油和天然气（以及 OANDA 的铜）按纽约 18:00 的交易时段画线（冬令时即东八区早上 7 点），布伦特原油（UKOIL、BCOUSD）和 biquote 的 LME 工业金属（铜、铝、锌、铅、镍）按伦敦 01:00 开盘画线（冬令时即东八区 09:00），货币对按各自日线开盘切日（OANDA 伦敦 0:00、biquote UTC 0:00）；加密货币可在「设置 › 坐标 › 一天的起点」选择按图表时区 0 点或 UTC 0 点切日。

</details>

<details>
<summary><b>macOS 提示「无法打开」或 Windows 弹出 SmartScreen？</b></summary>

个人开源项目未购置商业代码签名证书。macOS 请先把 `OpenBar.app` 拖入「应用程序」，再到「系统设置 › 隐私与安全性」点击「仍要打开」，或执行 `xattr -dr com.apple.quarantine /Applications/OpenBar.app`；Windows 点击「更多信息」再点「仍要运行」即可。

</details>

<details>
<summary><b>更新装不上怎么办？</b></summary>

应用内更新需要写入程序所在目录：macOS 必须拖到「应用程序」后运行（不要直接在 DMG 里启动），Windows 解压到非 `Program Files` 目录。连 GitHub 同样走系统代理；实在不行可直接到 Releases 下载新版覆盖，设置和画线均存放在用户数据目录不会丢失。

</details>

<details>
<summary><b>为什么不把字体打包进去？</b></summary>

样式声明了 `MiSans, system-ui`：系统装了 [MiSans](https://hyperos.mi.com/font/zh/download/) 会自动启用，未安装时使用系统默认字体，以保持安装包精简。

</details>

---

<details>
<summary><b>自己打的周期（6 分、90 分、2 日线）是怎么来的？</b></summary>

交易所没有的周期，用它有的、能整除这个周期的最大那一档拼出来：币安 6 分钟用 3 分钟拼，7 分钟用 1 分钟拼。币的分钟、小时线每天从 UTC 0 点重新起算，除不尽一天的（7 分、5 小时）当天最后一根短一些，和 TradingView 一样；股票、期货从每段交易时段的开头起算。几日线：币按自然日，股票、期货按交易日（2 日线就是两个交易日，碰上假期那根少一天）；几周从周一起算，几个月从 1 月起算。拼出来的线能看多远，取决于拼它的那一档有多远：A 股、港股的 1 分钟、5 分钟线只有最近几天到一个多月，雅虎的 1 分钟线 30 天。币安的 8 小时、3 日、6 小时线用这个办法拼出来，和币安自己的逐根对过，开高低收和成交量一致。

</details>

## 构建、开发与发版

### 测试与截图脚本

- **离屏 UI 测试**：使用 MyGo `ui.Tester` 在不联网状态下验证真实点击、拖拽与布局；设置 `CANDLE_SHOTS=<目录> go test` 可导出画面 PNG。
- **实网行情回归**：
  - `CANDLE_LIVE=1 go test -run TestLive .`（Binance 加载、推送、翻页与指标增量校验）
  - `CANDLE_LIVE=1 go test -run TestExchangesLive ./market`（Bybit / MEXC，需代理）
  - `CANDLE_LIVE=1 go test -run TestYahooForexLive ./market`（Yahoo 外汇，需代理）
  - `CANDLE_LIVE=1 go test -run TestTencentLive -v ./market`（东财/腾讯双源与自动兜底）
- **多语言校验**：所有中文文案通过 `lang.T` / `lang.F` 翻译至 `work/lang/en.go`，`go test ./lang` 与 `TestEnglishShowsNoChinese` 会强制拦截漏翻。
- **刷新官网与 README 截图**：英文截图运行 `cd work && CANDLE_README=<目录> CANDLE_README_LANG=en go test -run TestReadmeShots .` 与 `python tools/shots.py <目录> docs/screenshots/en`；中文截图去掉 `CANDLE_README_LANG=en` 输出到 `docs/screenshots`（需 Pillow，可用 `uv run --with pillow python ...`）。

### 更新 Windows 资源与 macOS 图标

图标母版位于 [docs/icon.svg](docs/icon.svg) 与 [docs/icon-macos.svg](docs/icon-macos.svg)。改版本或图标后重新生成两份 `.syso`：

```powershell
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --icon assets/icon.png --manifest gui --product-name OpenBar --file-description "OpenBar K 线图" --product-version 0.20.0 --file-version 0.20.0 --original-filename OpenBar.exe
cd cmd/candleshim
go run github.com/tc-hib/go-winres@v0.3.3 simply --arch amd64 --icon ../../assets/icon.png --manifest gui --product-name OpenBar --file-description "OpenBar（原 Candle）" --product-version 0.20.0 --file-version 0.20.0 --original-filename Candle.exe
```

重新生成 macOS 图标：

```sh
go run tools/macicon.go docs/icon-macos.svg work/assets/icon-macos.png
```

### 发版流程

使用 [`tools/release.go`](tools/release.go) 自动完成版本同步、Windows `.syso` 与 `Candle.exe` 转接程序构建、双平台并行 `mygo build`、DMG/ZIP 打包和并发上传：

1. **一次性预装工具**（装进 `GOBIN`，省去每次 `go run` 编译开销）：

   ```sh
   go run tools/release.go setup
   ```

2. 若改动了 `work/go.mod`，先在根目录运行 `go run tools/licenses.go` 同步 `licenses/`。
3. 生成或编辑 [`CHANGELOG.md`](CHANGELOG.md) 顶部的 `## <版本>` 说明：

   ```sh
   openbar-release changelog 0.20.0
   ```

4. 一键测试、改版本号、提交打 tag 并发布：

   ```sh
   # 本机全并行签名构建 + 并发上传（私钥不出本机）
   openbar-release cut 0.20.0 -mode local

   # 或仅推送 tag，由 GitHub Actions (.github/workflows/release.yml) 双端并行构建发布
   # （需先在仓库 Secrets 配置 MYGO_UPDATER_PRIVATE_KEY）
   openbar-release cut 0.20.0 -mode tag
   ```

分步调用同样支持：`openbar-release bump <版本>`、`openbar-release build`、`openbar-release upload -publish`。私钥默认读取 `$HOME/Library/Application Support/mygo/update-keys/Candle/mygo-update.key`（权限 600，绝不提交到仓库），也可通过 `MYGO_UPDATER_PRIVATE_KEY` 传入；公钥配置在 `work/mygo.json` 的 `updates.publicKey`。

### 官网维护

GitHub Pages 官网直接从 `main` 分支的 `docs/` 发布（零构建步骤）。修改产品能力时保持 [README.md](README.md)（英文默认）、[README.zh-CN.md](README.zh-CN.md)（中文）、[docs/index.html](docs/index.html)（英文默认）、[docs/zh.html](docs/zh.html)（中文）、[docs/llms.txt](docs/llms.txt) 和 [docs/sitemap.xml](docs/sitemap.xml) 同步。

---

## 致谢与许可证

- [MyGo](https://github.com/egoist/mygo)：原生跨平台界面库
- [coder/websocket](https://github.com/coder/websocket)：实时行情 WebSocket
- [Binance](https://developers.binance.com/docs/binance-spot-api-docs)、[Bybit](https://bybit-exchange.github.io/docs/v5/intro)、[MEXC](https://mexcdevelop.github.io/apidocs/)：公开行情接口
- [TradingView](https://www.tradingview.com/)：图表交互与指标口径参照
- [MiSans](https://hyperos.mi.com/font/zh/download/)：可选字体（未随包分发）

OpenBar 以 [MIT](LICENSE) 协议开源。内置的第三方开源许可文本位于 [`licenses/`](licenses/)。本项目与 TradingView、Binance、OKX、Bitget、Bybit、MEXC 无隶属关系，不构成任何投资建议。

**同作者的其他 MyGo 应用**：[Mami](https://github.com/margbug01/mami) · [MySpotify](https://github.com/margbug01/MySpotify) · [MyShoes](https://github.com/margbug01/ShoesGUI) · [OpenBar](https://github.com/margbug01/OpenBar)
