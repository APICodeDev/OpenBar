package main

// readme is the indicators folder's README: for the user, and for an agent
// asked to write an indicator. It holds no backquotes, being one string.
const readme = `<!-- ` + readmeVersion + ` -->
# OpenBar 自定义指标

这个文件夹里的 .pine 文件就是 OpenBar 的自定义指标。写法是 TradingView 的 Pine Script（v5 / v6 的大部分，v4 也能跑一部分）。

- OpenBar 开着时，每 1.5 秒看一次这个文件夹。**新放进来的文件会自动加到当前图表上**；已经在图上的，文件一改马上重算。
- 顶栏「指标」›「自定义」里能新建、从剪贴板导入、编辑、删除，也能把这里的指标加到图上。
- 写错了不会崩：图上会提示错在第几行，编辑器里也会标出来。

## 给 Agent 的说明

用户让你给 OpenBar 写指标时，照下面做：

1. 一个指标一个文件，放在这个文件夹，扩展名 .pine，UTF-8 编码。**文件名就是它在 OpenBar 里的身份**，改名等于换了一个指标（图上那个会变成「找不到脚本」）。显示的名字取 indicator() 的第一个参数。
2. 第一行写 //@version=6，必须有一行 indicator("名字", overlay = true 或 false)：overlay = true 画在 K 线上，false 画在 K 线下面单独一栏。
3. 写完等 2 秒，读同一文件夹的 _status.json：每个文件一条，ok 为 false 时 error 里写着第几行、什么错，改好再看一次。warnings 是 OpenBar 跳过的东西（比如还不支持的 label、line 方法）。
4. 改已有的指标就直接改它的文件；要新的就新建文件，别改别人的文件名。
5. 不要写这个文件夹以外的东西，也不用碰 OpenBar 的设置。

## 支持什么

- 声明：indicator(title, shorttitle, overlay, format, precision)。study() 也认。
- 输入（会出现在指标设置里，用户能改）：input.int、input.float（minval、maxval、step、options）、input.bool、input.source、input.string（带 options 是下拉框）、input.color，以及 input()。
- 语法：变量、var / varip、:= 和 += -= *= /=、if / else if / else、for i = a to b by s、while、break / continue、switch（有值和无值两种）、if 和 switch 当表达式用、三元 ?:、历史引用 x[n]、自定义函数（单行和多行，可以返回 [a, b]）、[a, b] = f() 解构、类型写法（float x = na）、一行写几条（a = 0, b = 0）。
- 数组：var array<float> a = array.new<float>()（也认 float[] a、array.new_float、array.from），a.push(x) 这样的方法写法，for x in a 和 for [i, x] in a；函数有 new_* from size get set push pop shift unshift insert remove clear first last indexof lastindexof includes min max sum avg median stdev variance range sort reverse fill copy concat slice，下标可以是负数（从尾数）。slice 给的是一份拷贝，改它不影响原数组。元素可以是数、颜色、真假、画的对象、chart.point 和自定义类型的对象，不能是文字。
- 数据：open high low close volume hl2 hlc3 ohlc4 hlcc4 time time_close bar_index last_bar_index，barstate.*、syminfo.mintick / ticker、timeframe.period / isintraday / isdaily…、timeframe.change("D")、time("D")、year month dayofmonth dayofweek hour minute（按交易所时区：加密货币是 UTC，美股纽约，期货芝加哥，外汇伦敦）。
- ta：sma ema rma wma vwma hma alma swma linreg stdev variance dev median percentrank highest lowest highestbars lowestbars range change mom roc rsi cci stoch mfi cmo tsi wpr tr atr bb bbw kc kcw macd dmi sar supertrend vwap obv accdist cum max min cross crossover crossunder rising falling barssince valuewhen pivothigh pivotlow correlation nvi pvi。
- math：abs max min avg sum sqrt pow exp log log10 round floor ceil sign sin cos tan asin acos atan todegrees toradians round_to_mintick pi e。
- 其他：na nz fixnan int float bool、color.new color.rgb color.from_gradient color.r/g/b/t 和 color.red 这类颜色、str.tostring（format 可以是 "#.##"、"#,##0.00" 这样的格式，或 format.mintick / format.percent / format.volume）、str.format（{0}，以及 {0,number,#.##} 和 integer / percent / currency；date、time 还不支持，按 {0} 写出）。
- 画：plot（style_line linebr stepline histogram columns circles cross area，color 可以每根 K 线不同，linewidth、offset、display = display.none）、hline、fill（两个 plot 或两个 hline，可用纯色或指定上下边界与端点颜色的渐变）、plotcandle（可分别设置实体、影线和边框颜色）、plotbar、barcolor、bgcolor、plotshape、plotchar、plotarrow。
- label：label.new(x, y, text, xloc, yloc, color, style, textcolor, size)、label.delete、label.copy、label.set_*（text xy x y xloc yloc color textcolor style size）、label.get_x / get_y / get_text，以及 lb.set_text(...) 这样的方法写法；style 的各种 label.style_*；indicator 的 max_labels_count（默认 50，最多 500，多了删最早的）。str.tostring(x, format.mintick) 按品种的最小变动价位显示。
- line：line.new(x1, y1, x2, y2, xloc, extend, color, style, width)、delete、copy、get_x1 / x2 / y1 / y2、get_price、set_*（x1 x2 y1 y2 xy1 xy2 xloc extend color style width first_point second_point）；line.style_solid / dashed / dotted / arrow_left / arrow_right / arrow_both，extend.none / left / right / both；max_lines_count。
- linefill：linefill.new(line1, line2, color) 给两条 line 之间着色；set_color、get_line1、get_line2、copy、delete 也可用方法写法。填充跟着边线移动、延伸，删除任一边线会删除填充。
- box：box.new(left, top, right, bottom, border_color, border_width, border_style, extend, xloc, bgcolor, text, text_size, text_color, text_halign, text_valign)、delete、copy、get_left / right / top / bottom / text、set_*（left right top bottom lefttop rightbottom xloc extend border_color border_width border_style bgcolor text text_color text_size text_halign text_valign）；text.align_*；max_boxes_count。
- chart.point：chart.point.new / now / from_index / from_time / copy，p.index、p.time、p.price；label.new、line.new、box.new 都能用点来定位。
- polyline：polyline.new(points, curved, closed, xloc, line_color, fill_color, line_style, line_width) 接收 chart.point 数组。用 polyline.delete(id) 或 id.delete() 删除。max_polylines_count 默认 50，最多 100。
- label.all、line.all、linefill.all、box.all、polyline.all，和 array<line> 这类放对象的数组（for l in lines、l.delete() 都行）。
- 自定义类型：type pivot 下面每行一个字段（float price、int bar = bar_index、line ln、array<float> xs，也可以是别的自定义类型），pivot.new(…) 按顺序或字段名给值，没给的用默认值（每次 new 时现算），bool 默认 false；p.price 读，p.price := x、+= 改，p.ln.delete()、pivots.get(0).price 这样连着写也行；pivot.copy(p) 或 p.copy() 复制。var 拿着的对象一直留着，它字段里、数组里的对象和数组也留着。
- 方法：method touch(pivot this, float x) => …，用 p.touch(x) 调用；第一个参数可以是自定义类型、array<…>、line 这些，同名方法按第一个参数的类型选。
- request.security(syminfo.tickerid, tf, 表达式)：本品种更大周期的数据，如 1 小时图上取 4 小时、日线、周线、月线；品种支持 syminfo.tickerid、""、ticker.standard / modify / heikinashi，周期支持 input.timeframe、timeframe.from_seconds 等动态文字。表达式可以是 [a, b] 这样几个数，里面能用 ta.*、输入、input.source 和外层序列；lookahead、gaps 都认。
- table：table.new(position, columns, rows, bgcolor, frame_color, frame_width, border_color, border_width)、table.cell(…, text, width, height, text_color, text_halign, text_valign, text_size, bgcolor)、cell_set_*、set_position / bgcolor / frame_* / border_*、merge_cells、clear、delete、table.all，也能写成 t.cell(...)；position.* 九个位置。指标设置里的「表格」可以把它藏起来。
- runtime.error(消息) 让脚本停下，图例里用红字写出原因；log.info / warning / error(消息或 "{0}" 格式, 参数…) 记下日志（最新 500 条，pinecheck 会打出来）。
- alertcondition(条件, 标题, 消息) 和 alert(消息, 频率)：可在指标设置或警报弹窗里直接为自定义指标创建条件警报或画线穿过警报。
- size.*、line.style_*、shape.*、extend.* 这些常量和 TradingView 一样是文字，能放进 input.string 的选项、string 字段和自己的常量（TINY = size.tiny）。

## 不支持什么

- request.security 拿别的品种的数据：会报错；比图表更小的周期按图表本身的 K 线算。
- library、import、enum、matrix / map、文字的数组（array<string>，所以 str.split 也不行）：会报错。

## 一个例子

~~~
//@version=6
indicator("双均线交叉", overlay = true)
fastLen = input.int(9, "快线", minval = 1)
slowLen = input.int(21, "慢线", minval = 1)
fast = ta.ema(close, fastLen)
slow = ta.ema(close, slowLen)
plot(fast, "快线", color = color.orange)
plot(slow, "慢线", color = color.blue)
plotshape(ta.crossover(fast, slow), "金叉", shape.triangleup, location.belowbar, color.green, size = size.small)
plotshape(ta.crossunder(fast, slow), "死叉", shape.triangledown, location.abovebar, color.red, size = size.small)
~~~
`
