package main

// readmeEn is the indicators folder's README in English.
const readmeEn = `<!-- ` + readmeVersion + ` en -->
# OpenBar custom indicators

The .pine files in this folder are OpenBar's custom indicators, written in TradingView's Pine Script (most of v5 and v6; some of v4 runs too).

- While OpenBar is open it looks at this folder every 1.5 seconds. **A file newly put here is added to the chart on its own**; one already on the chart is worked out again as soon as its file changes.
- Indicators › Custom on the top bar makes new ones, imports one from the clipboard, edits and deletes them, and adds this folder's to the chart.
- A mistake breaks nothing: the chart says which line is wrong, and the editor marks it.

## For agents

When the user asks you to write an indicator for OpenBar:

1. One indicator to a file, in this folder, named .pine, in UTF-8. **The file's name is the indicator's identity in OpenBar**: renaming it makes it another indicator (the one on the chart then reads "script file not found"). The name shown is indicator()'s first argument.
2. Start with //@version=6, and have one line indicator("Name", overlay = true or false): overlay = true draws over the bars, false in a pane of its own under them.
3. When done, wait 2 seconds and read _status.json in the same folder: one entry a file; when ok is false, error says which line and what is wrong; fix it and look again. warnings are what OpenBar skips (label or line methods it does not support yet, say).
4. To change an indicator, change its file; for a new one, make a new file, and do not rename others' files.
5. Write nothing outside this folder, and leave OpenBar's settings alone.

## What works

- Declarations: indicator(title, shorttitle, overlay, format, precision); study() too.
- Inputs (shown in the indicator's settings for the user to change): input.int, input.float (minval, maxval, step, options), input.bool, input.source, input.string (a drop-down with options), input.color, and input().
- Syntax: variables, var / varip, := and += -= *= /=, if / else if / else, for i = a to b by s, while, break / continue, switch (with and without a value), if and switch as expressions, the ternary ?:, history references x[n], functions of your own (one line and several, returning [a, b] too), [a, b] = f() destructuring, type annotations (float x = na), several statements on a line (a = 0, b = 0).
- Arrays: var array<float> a = array.new<float>() (float[] a, array.new_float and array.from too), methods like a.push(x), for x in a and for [i, x] in a; the functions new_* from size get set push pop shift unshift insert remove clear first last indexof lastindexof includes min max sum avg median stdev variance range sort reverse fill copy concat slice, with negative indices counting from the end. slice gives a copy: changing it leaves the array as it was. Elements are numbers, colors, bools, drawings, chart.points and objects of your own types, not text.
- Data: open high low close volume hl2 hlc3 ohlc4 hlcc4 time time_close bar_index last_bar_index, barstate.*, syminfo.mintick / ticker, timeframe.period / isintraday / isdaily…, timeframe.change("D"), time("D"), year month dayofmonth dayofweek hour minute (in the exchange's time zone: UTC for crypto, New York for US stocks, Chicago for futures, London for forex).
- ta: sma ema rma wma vwma hma alma swma linreg stdev variance dev median percentrank highest lowest highestbars lowestbars range change mom roc rsi cci stoch mfi cmo tsi wpr tr atr bb bbw kc kcw macd dmi sar supertrend vwap obv accdist cum max min cross crossover crossunder rising falling barssince valuewhen pivothigh pivotlow correlation nvi pvi.
- math: abs max min avg sum sqrt pow exp log log10 round floor ceil sign sin cos tan asin acos atan todegrees toradians round_to_mintick pi e.
- Also: na nz fixnan int float bool, color.new color.rgb color.from_gradient color.r/g/b/t and colors like color.red, str.tostring (its format a pattern like "#.##" or "#,##0.00", or format.mintick / format.percent / format.volume), str.format ({0}, and {0,number,#.##} or integer / percent / currency; date and time are not yet supported and write the value as {0} does).
- Drawing: plot (style_line linebr stepline histogram columns circles cross area; color may differ bar by bar; linewidth, offset, display = display.none), hline, fill (two plots or two hlines, with a solid color or a gradient with upper and lower bounds and colors), plotcandle (separate body, wick and border colors), plotbar, barcolor, bgcolor, plotshape, plotchar, plotarrow.
- Labels: label.new(x, y, text, xloc, yloc, color, style, textcolor, size), label.delete, label.copy, label.set_* (text xy x y xloc yloc color textcolor style size), label.get_x / get_y / get_text, and methods like lb.set_text(...); every label.style_*; indicator's max_labels_count (50 unless given, 500 at most; past it the oldest go). str.tostring(x, format.mintick) shows the market's tick.
- Lines: line.new(x1, y1, x2, y2, xloc, extend, color, style, width), delete, copy, get_x1 / x2 / y1 / y2, get_price, set_* (x1 x2 y1 y2 xy1 xy2 xloc extend color style width first_point second_point); line.style_solid / dashed / dotted / arrow_left / arrow_right / arrow_both, extend.none / left / right / both; max_lines_count.
- Line fills: linefill.new(line1, line2, color) shades between two lines. Use set_color, get_line1, get_line2, copy and delete as functions or methods. The fill follows its lines and disappears when either line is deleted.
- Boxes: box.new(left, top, right, bottom, border_color, border_width, border_style, extend, xloc, bgcolor, text, text_size, text_color, text_halign, text_valign), delete, copy, get_left / right / top / bottom / text, set_* (left right top bottom lefttop rightbottom xloc extend border_color border_width border_style bgcolor text text_color text_size text_halign text_valign); text.align_*; max_boxes_count.
- chart.point: chart.point.new / now / from_index / from_time / copy, p.index, p.time, p.price; label.new, line.new and box.new take points too.
- Polylines use polyline.new(points, curved, closed, xloc, line_color, fill_color, line_style, line_width) with an array of chart.points. Delete one with polyline.delete(id) or id.delete(). max_polylines_count defaults to 50 and is capped at 100.
- label.all, line.all, linefill.all, box.all, polyline.all, and arrays of them like array<line> (for l in lines and l.delete() work).
- Types of your own: type pivot with a field a line below it (float price, int bar = bar_index, line ln, array<float> xs, or another type of yours); pivot.new(…) takes values in order or by field name, the rest their defaults (worked out at each new), false for a bool; read p.price, change it with p.price := x or +=, chain as p.ln.delete() or pivots.get(0).price; copy with pivot.copy(p) or p.copy(). An object a var holds stays, and so do the objects and arrays in its fields and arrays.
- Methods: method touch(pivot this, float x) => …, called as p.touch(x); the first parameter can be a type of yours, an array<…>, a line and so on, and methods of one name are told apart by its type.
- request.security(syminfo.tickerid, tf, expression): the chart's market at a longer interval, with syminfo.tickerid, "", or ticker.standard / modify / heikinashi, and dynamic intervals such as input.timeframe or timeframe.from_seconds. The expression can be numbers as [a, b], with ta.*, inputs, input.source and outer series in it; lookahead and gaps are honored.
- Tables: table.new(position, columns, rows, bgcolor, frame_color, frame_width, border_color, border_width), table.cell(…, text, width, height, text_color, text_halign, text_valign, text_size, bgcolor), cell_set_*, set_position / bgcolor / frame_* / border_*, merge_cells, clear, delete, table.all, or as methods like t.cell(...); the nine position.* places. Tables in Indicator Settings hides them.
- runtime.error(message) stops the script and its legend says why in red; log.info / warning / error(message, or a "{0}" format and its arguments) keep log entries (the newest 500; pinecheck prints them).
- alertcondition(condition, title, message) and alert(message, freq): add alerts on custom indicators from Indicator Settings or the Alerts dialog.
- size.*, line.style_*, shape.*, extend.* and the like are text, as in TradingView: they go in input.string's options, string fields and constants of your own (TINY = size.tiny).

## What does not

- request.security on other markets: an error; at an interval shorter than the chart's, it works on the chart's own bars.
- library, import, enum, matrix / map, arrays of text (array<string>, so str.split too): an error.

## An example

~~~
//@version=6
indicator("EMA cross", overlay = true)
fastLen = input.int(9, "Fast", minval = 1)
slowLen = input.int(21, "Slow", minval = 1)
fast = ta.ema(close, fastLen)
slow = ta.ema(close, slowLen)
plot(fast, "Fast", color = color.orange)
plot(slow, "Slow", color = color.blue)
plotshape(ta.crossover(fast, slow), "Golden cross", shape.triangleup, location.belowbar, color.green, size = size.small)
plotshape(ta.crossunder(fast, slow), "Death cross", shape.triangledown, location.abovebar, color.red, size = size.small)
~~~
`
