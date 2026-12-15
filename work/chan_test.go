package main

import (
	"math"
	"testing"

	"candle/market"
)

// chanPath is bars walking straight between the turning points, eight bars
// to a leg, each bar's range a little wider than its body.
func chanPath(turns ...float64) []market.Bar {
	var bars []market.Bar
	for i := 1; i < len(turns); i++ {
		for s := range 8 {
			o := turns[i-1] + (turns[i]-turns[i-1])*float64(s)/8
			c := turns[i-1] + (turns[i]-turns[i-1])*float64(s+1)/8
			bars = append(bars, makeBar(len(bars), o, max(o, c)+0.2, min(o, c)-0.2, c))
		}
	}
	return bars
}

// 缠论 finds the zone three overlapping strokes make, and the type-3 buy
// point where the pullback after leaving it stays above it; it draws the
// same objects bar by bar as in one run.
func TestChanZoneAndThirdBuy(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 105, 112)
	_, m := runShippedScript(t, "chan", bars, nil)

	boxes := m.Boxes()
	if len(boxes) == 0 {
		t.Fatal("no zone")
	}
	z := boxes[0]
	if math.Abs(z.Top-90) > 0.5 || math.Abs(z.Bottom-84) > 0.5 {
		t.Fatalf("zone %.2f–%.2f, want 84–90: the overlap of the first three strokes", z.Bottom, z.Top)
	}
	var buys, sells int
	for _, lb := range m.Labels() {
		switch lb.Text {
		case "3B":
			buys++
			if math.Abs(lb.Y-95) > 0.5 || lb.Y <= z.Top {
				t.Fatalf("3B at %.2f, want the pullback's low 95, above the zone's top %.2f", lb.Y, z.Top)
			}
		case "3S":
			sells++
		default:
			if han(lb.Text) {
				t.Errorf("label %q is Chinese", lb.Text)
			}
		}
	}
	if buys != 1 || sells != 0 {
		t.Fatalf("%d 3B and %d 3S, want one 3B", buys, sells)
	}

	k, _ := kindOf("chan")
	if n := len(k.script.Alerts); n != 7 {
		t.Fatalf("%d alert conditions, want 7", n)
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// The pullback that makes a type-3 buy point is the first stroke of the next
// zone (#73): from its top at 105 down to 95, up to 115 and down to 98, the
// zone is 98–105, beginning at that top, not 98–115 from the strokes after.
func TestChanZoneAfterThirdBuyStartsWithThePullback(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 98, 125, 118, 130)
	_, m := runShippedScript(t, "chan", bars, nil)
	boxes := m.Boxes()
	if len(boxes) != 2 {
		t.Fatalf("%d zones, want two: %+v", len(boxes), boxes)
	}
	z := boxes[1]
	if math.Abs(z.Top-105) > 0.5 || math.Abs(z.Bottom-98) > 0.5 {
		t.Fatalf("zone %.2f–%.2f, want 98–105", z.Bottom, z.Top)
	}
	if math.Abs(bars[z.Left].H-105.2) > 0.01 {
		t.Fatalf("the zone begins at bar %d (high %.2f), not at the pullback's top", z.Left, bars[z.Left].H)
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// Strokes alternate up and down, and each spans at least the bars the
// input asks between its fractals.
func TestChanStrokesAlternate(t *testing.T) {
	bars := chanPath(100, 80, 90, 84, 92, 85, 105, 95, 115, 105, 112, 90, 98, 70)
	_, m := runShippedScript(t, "chan", bars, nil)
	prev, strokes := 0.0, 0
	for _, l := range m.Lines() {
		if l.Width != 1 {
			continue
		}
		strokes++
		d := math.Copysign(1, l.Y2-l.Y1)
		if d == prev {
			t.Fatalf("two strokes the same way in a row: %+v", l)
		}
		if l.X2-l.X1 < 4 {
			t.Fatalf("stroke over %d bars: %+v", l.X2-l.X1, l)
		}
		prev = d
	}
	if strokes < 10 {
		t.Fatalf("%d strokes for 13 legs", strokes)
	}
}

// A stroke runs from its highest high to its lowest low (#73): after a top,
// a lower low two bars on is too near to end a stroke, and a later bottom
// above it cannot end one either, so the up stroke carries on to the next
// higher top.
func TestChanStrokeEndsAtItsExtreme(t *testing.T) {
	bars := chanPath(120, 100, 130)
	for _, b := range [][4]float64{
		{130, 131, 128, 129}, // the top
		{129, 129.5, 122, 123},
		{123, 126, 110, 112}, // a lower low, two bars after the top
		{112, 127, 115, 125},
		{125, 128, 119, 127},
		{126, 126, 118, 119},
		{119, 123, 116, 117}, // a bottom far enough on, above that low
		{117, 127, 120, 126},
	} {
		bars = append(bars, makeBar(len(bars), b[0], b[1], b[2], b[3]))
	}
	for i := 1; i <= 8; i++ {
		bars = append(bars, makeBar(len(bars), 125+2*float64(i), 127+2*float64(i), 121+2*float64(i), 126+2*float64(i)))
	}
	for i := 1; i <= 8; i++ {
		bars = append(bars, makeBar(len(bars), 143-2*float64(i), 143.5-2*float64(i), 140-2*float64(i), 141-2*float64(i)))
	}
	assertStrokesSpanTheirBars(t, bars)
}

// A top past where the last stroke began, too near its bottom for a stroke
// of its own, breaks that stroke (笔破坏, #73): the stroke before it runs on
// to the new top, and the fall after starts there.
func TestChanStrokeBroken(t *testing.T) {
	bars := chanPath(120, 100, 130)
	for _, b := range [][4]float64{
		{130, 131, 128, 129}, // the top
		{129, 129.5, 126, 127},
		{127, 127.5, 124, 125},
		{125, 125.5, 122, 123},
		{123, 123.5, 120, 121}, // a bottom four bars on: a stroke
		{121, 124, 120.5, 123},
		{123, 133, 122, 132}, // past the top, two bars on
		{132, 132.5, 128, 129},
	} {
		bars = append(bars, makeBar(len(bars), b[0], b[1], b[2], b[3]))
	}
	for i := 1; i <= 8; i++ {
		bars = append(bars, makeBar(len(bars), 129-3*float64(i), 129.5-3*float64(i), 126-3*float64(i), 126.5-3*float64(i)))
	}
	for i := 1; i <= 6; i++ {
		bars = append(bars, makeBar(len(bars), 103+2*float64(i), 105.5+2*float64(i), 102.5+2*float64(i), 105+2*float64(i)))
	}
	assertStrokesSpanTheirBars(t, bars)
}

// assertStrokesSpanTheirBars fails when a stroke has a bar between its ends
// reaching past them.
func assertStrokesSpanTheirBars(t *testing.T, bars []market.Bar) {
	t.Helper()
	_, m := runShippedScript(t, "chan", bars, nil)
	strokes := 0
	for _, l := range m.Lines() {
		if l.Width != 1 {
			continue
		}
		strokes++
		hi, lo := max(l.Y1, l.Y2), min(l.Y1, l.Y2)
		for i := l.X1; i <= l.X2; i++ {
			if bars[i].H > hi || bars[i].L < lo {
				t.Fatalf("stroke %.2f→%.2f over bars %d–%d, but bar %d reaches %.2f–%.2f", l.Y1, l.Y2, l.X1, l.X2, i, bars[i].L, bars[i].H)
			}
		}
	}
	if strokes == 0 {
		t.Fatal("no stroke")
	}
	assertIncrementalObjectsMatch(t, "chan", bars, nil)
}

// 605098's days from 02-12 to 05-22 of 2026 (#91): the rise from the 42.30
// low of 03-04 to the 66.80 high of 04-23 is one stroke. Its pullback from
// 54.24 to 48.15 is no stroke, as a lower low (46.88) lies between, so no
// 3B stands on it.
func TestChanStrokeOverAShallowPullback(t *testing.T) {
	var bars []market.Bar
	for _, b := range [][4]float64{
		{46.59, 46.59, 45.6, 46.07},
		{46.18, 46.18, 44.73, 44.85},
		{45.26, 45.88, 43.15, 43.99},
		{43.7, 44.21, 43.1, 44.03},
		{43.96, 44.8, 43.55, 43.85},
		{43.85, 43.9, 43, 43.68},
		{43.64, 45.2, 43.05, 44.8},
		{45.22, 47.5, 44.27, 44.54},
		{44.15, 44.5, 42.3, 43.6},
		{45.14, 48.26, 44.7, 48.26},
		{48.2, 49.16, 47.18, 48.49},
		{48.23, 50.96, 47.7, 50.36},
		{50.6, 51.5, 49, 50.35},
		{50.96, 51.75, 50.35, 51.11},
		{50.67, 52.86, 50.36, 52.22},
		{51.93, 53.99, 51.63, 52.72},
		{52.44, 53.8, 51.8, 53.75},
		{53.77, 54.24, 50.5, 51.78},
		{51.78, 53.59, 51.03, 53},
		{51.96, 52.99, 48.2, 49.8},
		{49.8, 51.19, 48.62, 48.77},
		{47.99, 49.35, 46.88, 47.3},
		{48.3, 50.04, 47.51, 49.85},
		{49.5, 50.04, 49.03, 49.82},
		{49.75, 50.99, 49.03, 49.37},
		{48.98, 49.59, 48.5, 49.09},
		{48.82, 50.8, 48.15, 50.53},
		{50.56, 51.85, 49.2, 49.85},
		{49.92, 50.5, 48.58, 50.2},
		{50, 50.96, 49.14, 50.71},
		{50.8, 52.11, 50.41, 52.05},
		{52.32, 53, 51.15, 52.2},
		{52.62, 54, 51.93, 54},
		{53.36, 54.18, 52.56, 53.15},
		{53.3, 54.57, 52.5, 54.33},
		{54.57, 55.3, 51.27, 51.71},
		{51.52, 52.51, 50.62, 51.68},
		{55, 57.15, 54.67, 57.15},
		{58.88, 61.37, 58.36, 60.27},
		{60.25, 62.35, 59.62, 60.83},
		{60.79, 61.8, 59.26, 59.75},
		{59.85, 64.68, 59.8, 64.1},
		{64.1, 64.1, 61.03, 63.84},
		{64.68, 66.8, 63.41, 65.1},
		{65, 65.3, 62.5, 63.95},
		{63.89, 64.93, 63.35, 63.85},
		{59.91, 63.68, 59.45, 61.32},
		{60.9, 61.45, 58.88, 59.7},
		{59.69, 60.2, 58.67, 58.75},
		{58.73, 59.6, 57.16, 58.98},
		{58, 58.72, 57.55, 58.2},
		{58.7, 58.98, 57.44, 58.48},
		{59.47, 59.88, 58.02, 58.48},
		{58.4, 62.44, 57.6, 62.44},
		{61.04, 61.75, 58.54, 60},
		{59.8, 60.77, 57.76, 58.41},
		{58.3, 58.77, 56.3, 57.3},
		{56.45, 57.19, 55.27, 55.8},
		{55.88, 56.5, 54.5, 55.22},
		{55.2, 55.53, 54.19, 54.54},
		{54.97, 55.01, 52.75, 53.07},
		{53.83, 53.83, 51, 52.06},
	} {
		bars = append(bars, makeBar(len(bars), b[0], b[1], b[2], b[3]))
	}
	_, m := runShippedScript(t, "chan", bars, nil)
	rise := false
	for _, l := range m.Lines() {
		if l.Width != 1 {
			continue
		}
		if l.Y1 == 42.30 && l.Y2 == 66.80 {
			rise = true
		}
		if l.Y1 == 54.24 || l.Y2 == 48.15 {
			t.Errorf("a stroke over the pullback: %.2f→%.2f over bars %d–%d", l.Y1, l.Y2, l.X1, l.X2)
		}
	}
	if !rise {
		t.Error("no stroke from 42.30 to 66.80")
	}
	for _, lb := range m.Labels() {
		if lb.Text == "3B" {
			t.Errorf("3B at bar %d, %.2f", lb.X, lb.Y)
		}
	}
	assertStrokesSpanTheirBars(t, bars)
}

// SSE:000688's days from 09-01 to 12-14 of 2026 (#97): up from the 1132.33
// low of 11-03 to 1364.88 on 11-12, down to 1156.57 on 11-26, and up to
// 1475.04 on 12-10. The 1429.61 top of 11-30 passes where the fall began
// but is too near its bottom for a stroke; the rise from that bottom makes
// one by 12-10, so the fall stands.
func TestChanStrokeStandsWhenTheNextOneForms(t *testing.T) {
	var bars []market.Bar
	for _, b := range [][4]float64{
		{1679.89, 1684.02, 1646.64, 1647.53},
		{1623.53, 1635.76, 1607.19, 1617.6},
		{1634.52, 1636.32, 1596.62, 1611.17},
		{1627.95, 1637.1, 1566.87, 1577.36},
		{1596.58, 1626.76, 1579.02, 1615.53},
		{1614.19, 1624.69, 1585.12, 1591},
		{1608.2, 1609.7, 1573.03, 1580.06},
		{1569.46, 1588, 1562.34, 1569.22},
		{1548.7, 1556.68, 1516.2, 1553.39},
		{1526.8, 1542.25, 1516.52, 1528.27},
		{1524.27, 1578.43, 1524.27, 1551.96},
		{1558.38, 1622.35, 1552.24, 1616.19},
		{1607.85, 1631.02, 1598.96, 1606.29},
		{1634.63, 1671.01, 1630.1, 1652.63},
		{1669.2, 1678.59, 1643.17, 1657.48},
		{1699.05, 1707.67, 1657.22, 1665.04}, // 09-22
		{1671.77, 1676.85, 1656.98, 1660.85},
		{1652.69, 1653.39, 1621.87, 1621.87},
		{1610.92, 1610.92, 1548.95, 1555.98},
		{1558.66, 1576.55, 1548.74, 1569.34},
		{1576.51, 1578.96, 1526.79, 1530.01},
		{1512.79, 1521.46, 1446.43, 1456.32},
		{1441.72, 1466.88, 1390, 1457.27},
		{1443.81, 1473.44, 1425.31, 1426.72},
		{1389.53, 1447.19, 1375.33, 1427.18},
		{1419.46, 1429.38, 1378.01, 1380.26},
		{1326.24, 1367.34, 1326.24, 1359.52},
		{1381.93, 1389.43, 1341.21, 1358.65},
		{1347.09, 1356.42, 1323.67, 1329.19},
		{1319.66, 1355.2, 1309.87, 1342.42},
		{1356.63, 1369.18, 1335.39, 1343.28},
		{1346.96, 1346.96, 1302.39, 1305.87},
		{1287.87, 1353.32, 1257.29, 1345.51},
		{1333.48, 1335.92, 1305.61, 1315.5},
		{1326.76, 1327.33, 1249.76, 1252.28},
		{1279.9, 1297.09, 1257.96, 1282.93},
		{1271.81, 1271.81, 1220.52, 1228.09},
		{1190.95, 1218.8, 1159.57, 1160.84},
		{1185.51, 1209.97, 1155.94, 1196.94},
		{1184.53, 1184.53, 1132.33, 1151.28}, // 11-03
		{1152.34, 1271.27, 1149.1, 1265.47},
		{1236.01, 1329.14, 1236.01, 1286.68},
		{1221.67, 1288.38, 1219.53, 1253.2},
		{1267.1, 1277.34, 1252.62, 1256.96},
		{1286.7, 1291.09, 1262.25, 1265.02},
		{1260.07, 1303.06, 1254.25, 1300.38},
		{1302.5, 1364.88, 1302.5, 1309.84}, // 11-12
		{1330.28, 1342.13, 1270.62, 1279.66},
		{1254.48, 1266.61, 1200.55, 1213.68},
		{1212.39, 1255.44, 1198.26, 1221.19},
		{1238.62, 1263.5, 1213.76, 1247.99},
		{1242.28, 1276.78, 1220.38, 1270.78},
		{1230.04, 1254.6, 1219.37, 1231.09},
		{1211.44, 1243.16, 1177.56, 1227.89},
		{1267.77, 1279.44, 1246.39, 1250.09},
		{1218.69, 1230.4, 1185.45, 1186.14},
		{1201.06, 1202.31, 1156.57, 1169.99}, // 11-26
		{1177.48, 1347.62, 1174.13, 1346.25},
		{1353.14, 1429.61, 1332.43, 1422}, // 11-30
		{1390.12, 1407.01, 1361.19, 1371.68},
		{1385.94, 1414.9, 1366.07, 1397.74},
		{1382.1, 1399.98, 1373.1, 1383.2},
		{1408.16, 1416.28, 1356.61, 1361.08},
		{1347.67, 1376.64, 1322.65, 1328.37},
		{1330.27, 1385.77, 1299.5, 1366.16},
		{1352.36, 1390.46, 1348.26, 1381},
		{1396.31, 1475.04, 1378.23, 1387.14}, // 12-10
		{1346.73, 1353.99, 1327.82, 1347.97},
		{1354.92, 1355.63, 1330.74, 1332.27},
	} {
		bars = append(bars, makeBar(len(bars), b[0], b[1], b[2], b[3]))
	}
	_, m := runShippedScript(t, "chan", bars, nil)
	want := map[[2]float64]bool{{1132.33, 1364.88}: false, {1364.88, 1156.57}: false, {1156.57, 1475.04}: false}
	for _, l := range m.Lines() {
		if k := [2]float64{l.Y1, l.Y2}; l.Width == 1 {
			if _, ok := want[k]; ok {
				want[k] = true
			}
		}
	}
	for k, ok := range want {
		if !ok {
			t.Errorf("no stroke %.2f→%.2f", k[0], k[1])
		}
	}
	assertStrokesSpanTheirBars(t, bars)
}
