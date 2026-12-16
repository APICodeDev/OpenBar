package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"path/filepath"
	"reflect"
	"testing"

	mygostyle "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func endpointCanvas(t *testing.T, d drawing) *image.RGBA {
	t.Helper()
	a := testApp()
	m := mapper{v: view{spacing: 1, offset: 318.5}, w: 320, h: 160,
		bars: fakeBars(2, 1000), iv: 1000, sc: prices{lo: 0, hi: 160}, ax: axis{h: 160, bottom: 1}}
	// Test points use screen coordinates; render them through the real mapper.
	for i := range d.Pts {
		d.Pts[i] = point{T: m.timeAt(float64(d.Pts[i].T)), P: 160 - d.Pts[i].P}
	}
	d.Color = hx("#ff00ff")
	tt := ui.NewTester(func() {
		ui.Box().Style(mygostyle.Width(320), mygostyle.Height(160)).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Fill(r, mygostyle.Hex("#000000"), 0)
			a.drawOne(p, r, m, paletteFor(true), &d)
		})
	}, 320, 160)
	t.Cleanup(tt.Close)
	tt.Frame()
	return tt.Image()
}

func endpointInk(img *image.RGBA, x, y int) int {
	return countPixels(img, ui.Rect{X: float32(x - 2), Y: float32(y - 2), W: 4, H: 4}, func(c color.RGBA) bool {
		return c.R > 180 && c.G < 80 && c.B > 180
	})
}

func TestPathEndpointPixels(t *testing.T) {
	for _, style := range []int{lineSolid, lineDashed, lineDotted} {
		for _, start := range []bool{false, true} {
			for _, end := range []bool{false, true} {
				t.Run(fmt.Sprintf("style%d/start%t/end%t", style, start, end), func(t *testing.T) {
					d := drawing{Kind: "path", Width: 2, Style: style, StartHead: triOf(start), EndHead: triOf(end),
						Pts: []point{{60, 120}, {60, 60}, {140, 60}, {260, 60}}}
					img := endpointCanvas(t, d)
					for _, c := range []struct {
						x, y int
						on   bool
					}{
						{54, 110, start}, {66, 110, start},
						{250, 54, end}, {250, 66, end},
						{54, 130, false}, {66, 130, false},
						{270, 54, false}, {270, 66, false},
					} {
						if n := endpointInk(img, c.x, c.y); (n > 0) != c.on {
							t.Errorf("arrow pixels at (%d,%d) = %d, want visible %t", c.x, c.y, n, c.on)
						}
					}
				})
			}
		}
	}
}

func TestPathEndpointRepeatedPoints(t *testing.T) {
	base := []point{{60, 120}, {60, 60}, {140, 60}, {260, 60}}
	for _, c := range []struct {
		name string
		pts  []point
	}{
		{"duplicate ends", []point{base[0], base[0], base[1], base[2], base[3], base[3]}},
		{"same screen ends", []point{base[0], {60, 120 + 1e-9}, base[1], base[2], {260, 60 + 1e-9}, base[3]}},
		{"subpixel ends", []point{base[0], {60, 120.25}, base[1], base[2], {260, 60.25}, base[3]}},
	} {
		t.Run(c.name, func(t *testing.T) {
			img := endpointCanvas(t, drawing{Kind: "path", Width: 2, StartHead: triOn, EndHead: triOn, Pts: c.pts})
			for _, xy := range [][2]int{{54, 110}, {66, 110}, {250, 54}, {250, 66}} {
				if endpointInk(img, xy[0], xy[1]) == 0 {
					t.Errorf("missing outward arrow barb at %v", xy)
				}
			}
		})
	}
}

func TestPathEndpointDegenerate(t *testing.T) {
	for _, c := range []struct {
		name string
		pts  []point
	}{
		{"empty", nil},
		{"single", []point{{160, 80}}},
		{"all equal", []point{{160, 80}, {160, 80}, {160, 80}}},
		{"short", []point{{160, 80}, {160, 80.25}, {160, 80.5}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := drawing{Kind: "path", Width: 2, StartHead: triOn, EndHead: triOn, Pts: c.pts}
			img := endpointCanvas(t, cloneDrawing(d))
			d.StartHead, d.EndHead = triOff, triOff
			plain := endpointCanvas(t, cloneDrawing(d))
			if !bytes.Equal(img.Pix, plain.Pix) {
				t.Fatal("a path without a usable segment drew an arrowhead")
			}
		})
	}
}

func TestPathEndpointOnlyPaths(t *testing.T) {
	for _, kind := range []string{"trend", "ray", "hline", "brush"} {
		t.Run(kind, func(t *testing.T) {
			d := drawing{Kind: kind, Width: 2, Pts: []point{{60, 80}, {260, 80}}}
			plain := endpointCanvas(t, cloneDrawing(d))
			d.StartHead, d.EndHead = triOn, triOn
			img := endpointCanvas(t, cloneDrawing(d))
			if !bytes.Equal(img.Pix, plain.Pix) {
				t.Fatal("path endpoint settings changed another drawing kind")
			}
		})
	}
}

func TestPathEndpointJSON(t *testing.T) {
	var legacy drawing
	if err := json.Unmarshal([]byte(`{"ID":1,"Kind":"path","Width":2,"Pts":[{"T":60,"P":80},{"T":260,"P":80}]}`), &legacy); err != nil {
		t.Fatal(err)
	}
	if legacy.StartHead != triDefault || legacy.EndHead != triDefault || legacy.StartHead.on(false) || !legacy.EndHead.on(true) {
		t.Fatalf("legacy endpoints = %v/%v", legacy.StartHead, legacy.EndHead)
	}
	img := endpointCanvas(t, cloneDrawing(legacy))
	if endpointInk(img, 70, 74) != 0 || endpointInk(img, 250, 74) == 0 {
		t.Fatal("legacy path did not render with a plain start and arrow end")
	}
	for _, start := range []tri{triDefault, triOff, triOn} {
		for _, end := range []tri{triDefault, triOff, triOn} {
			d := cloneDrawing(legacy)
			d.StartHead, d.EndHead = start, end
			b, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(b, &fields); err != nil {
				t.Fatal(err)
			}
			for name, value := range map[string]tri{"StartHead": start, "EndHead": end} {
				if _, present := fields[name]; present != (value != triDefault) {
					t.Errorf("%s presence for %v: %s", name, value, b)
				}
			}
			var roundtrip drawing
			if err := json.Unmarshal(b, &roundtrip); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(roundtrip, d) {
				t.Fatalf("JSON changed drawing: got %+v, want %+v", roundtrip, d)
			}
		}
	}
}

func TestPathEndpointSaveCloneDefaults(t *testing.T) {
	for _, start := range []bool{false, true} {
		for _, end := range []bool{false, true} {
			t.Run(fmt.Sprintf("start%t/end%t", start, end), func(t *testing.T) {
				a := testApp()
				a.file = filepath.Join(t.TempDir(), "settings.json")
				tt := newTester(a, true)
				t.Cleanup(tt.Close)
				m := a.mapper()
				d := drawing{ID: 1, Kind: "path", Width: 2, StartHead: triOf(start), EndHead: triOf(end),
					Pts: []point{m.snap(200, 300, false), m.snap(400, 250, false)}}
				a.setDrawings([]drawing{d})
				a.nextID, a.sel = 1, 1
				a.set.DrawDefaults = map[string]drawing{"path": styleOf(d)}
				a.save()
				if a.saveErr != "" {
					t.Fatal(a.saveErr)
				}
				kept := loadSettings(a.file)
				if !reflect.DeepEqual(kept.Drawings[a.symbol], []drawing{d}) || !reflect.DeepEqual(kept.DrawDefaults["path"], styleOf(d)) {
					t.Fatal("saved drawing or saved defaults lost endpoint choices")
				}
				a.set.DrawDefaults = kept.DrawDefaults
				fresh := a.newDrawing("path", 10, 2)
				if fresh.StartHead != d.StartHead || fresh.EndHead != d.EndHead || fresh.ID != 10 || len(fresh.Pts) != 2 || fresh.Pts[0] != (point{}) {
					t.Fatalf("new path from saved defaults = %+v", fresh)
				}
				trend := a.newDrawing("trend", 11, 2)
				if trend.StartHead != triDefault || trend.EndHead != triDefault {
					t.Fatal("path defaults leaked to another tool")
				}
				cp := cloneDrawing(d)
				cp.StartHead, cp.EndHead, cp.Pts[0].P = triDefault, triDefault, 1
				if !reflect.DeepEqual(drawings(a)[0], d) {
					t.Fatal("editing a clone changed its source")
				}
				a.copySelected()
				a.pasteClip()
				if ds := drawings(a); len(ds) != 2 || ds[1].StartHead != d.StartHead || ds[1].EndHead != d.EndHead || equalPts(ds[1].Pts, d.Pts) {
					t.Fatalf("copy/paste lost endpoints or displacement: %+v", ds)
				}
				a.undoDrawings()
				if !reflect.DeepEqual(drawings(a), []drawing{d}) {
					t.Fatal("undo failed to preserve endpoint choices")
				}
				a.redoDrawings()
				if ds := drawings(a); len(ds) != 2 || ds[1].StartHead != d.StartHead || ds[1].EndHead != d.EndHead {
					t.Fatal("redo lost endpoint choices")
				}
				delete(a.set.DrawDefaults, "path")
				fresh = a.newDrawing("path", 12, 2)
				if fresh.StartHead != triDefault || fresh.EndHead != triDefault || fresh.StartHead.on(false) || !fresh.EndHead.on(true) {
					t.Fatal("removing saved defaults did not restore legacy endpoints")
				}
			})
		}
	}
}
