package main

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"candle/lang"
)

// OpenBar updates itself with MyGo's signed updates. mygo build signs each
// platform's archive and manifest with the release key, and they go up with
// the GitHub release; work/mygo.json names the repository and holds the
// public key. The app reads its platform's manifest in the latest release,
// and downloads, checks and swaps in a newer version, then starts it. A build
// of go build, or a copy where it cannot write (still in the disk image), can
// only point to the releases page.

const releasesPage = "https://github.com/margbug01/OpenBar/releases"

type updateStage int

const (
	updateIdle updateStage = iota // not asked yet, or up to date
	updateChecking
	updateAvailable
	updateDownloading
	updateReady // the new version is in place, to start
)

// release is a newer version, and how to install it.
type release struct {
	Version, Notes string
	install        func(ctx context.Context, progress func(done, total int64)) error
}

// updates is where updating is at. Like the rest of application it belongs
// to the main thread: checks and downloads run with spawn and post back.
type updates struct {
	enabled  bool
	check    func(context.Context) (*release, error) // nil when up to date
	relaunch func()

	stage    updateStage
	found    *release
	progress float64 // of the download, 0–1
	err      string  // why the last check or download the user asked for failed
	detail   string  // and what it said
	checked  time.Time
	latest   bool // the last check found nothing newer
	autoPick choice[bool]
}

// myGoUpdates is the updater of a build of mygo build.
func myGoUpdates() updates {
	return updates{
		enabled: mygo.Updater.Enabled(),
		check: func(ctx context.Context) (*release, error) {
			u, err := mygo.Updater.Check(ctx)
			if err != nil || u == nil {
				return nil, err
			}
			return &release{Version: u.Version, Notes: u.Notes, install: u.Install}, nil
		},
		relaunch: func() { mygo.App.Relaunch() },
	}
}

// checkUpdate asks whether there is a newer version. manual is the user
// asking, who is told why it failed; a check of its own fails quietly.
func (a *application) checkUpdate(manual bool) {
	u := &a.upd
	if !u.enabled || u.stage == updateChecking || u.stage == updateDownloading || u.stage == updateReady {
		return
	}
	before, check := u.stage, u.check
	u.stage, u.err, u.detail = updateChecking, "", ""
	a.publishUI()
	a.spawn(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		found, err := check(ctx)
		a.post(func() {
			defer a.publishUI()

			u.checked = time.Now()
			switch {
			case err != nil:
				u.stage = before // a version found before is still there
				if manual {
					u.err, u.detail = lang.F("检查更新失败：%s", updateError(err)), err.Error()
				}
			case found == nil:
				u.stage, u.found, u.latest = updateIdle, nil, true
			default:
				u.stage, u.found, u.latest = updateAvailable, found, false
			}
		})
	})
}

// installUpdate downloads the update, checks its signature and puts it in
// place of this copy on the disk, then starts it. The version shown may have
// been found hours ago, and a release only installs the version it was found
// with, so it asks again first and installs the newest.
func (a *application) installUpdate() {
	u := &a.upd
	found, check := u.found, u.check
	if u.stage != updateAvailable || found == nil {
		return
	}
	u.stage, u.progress, u.err, u.detail = updateDownloading, 0, "", ""
	a.spawn(func() {
		cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
		if newest, err := check(cctx); err == nil && newest != nil {
			found = newest
			a.post(func() {
				defer a.publishUI()
				u.found = newest
			})
		}
		ccancel()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
		defer cancel()
		shown := -1
		err := found.install(ctx, func(done, total int64) {
			if total <= 0 {
				return
			}
			if pct := int(done * 100 / total); pct != shown { // a frame a percent, not a chunk
				shown = pct
				a.post(func() {
					defer a.publishUI()

					if u.stage == updateDownloading {
						u.progress = float64(pct) / 100
					}
				})
			}
		})
		a.post(func() {
			defer a.publishUI()

			if err != nil {
				u.stage, u.err, u.detail = updateAvailable, lang.F("更新没装上：%s", updateError(err)), err.Error()
				return
			}
			u.stage = updateReady
			a.restartForUpdate()
		})
	})
}

// restartForUpdate starts the new version. What the settings dialog shows
// and 确认 did not keep goes, as it would with 取消; the rest is saved as it
// changes.
func (a *application) restartForUpdate() {
	if a.editing {
		a.closeSettings(false)
	}
	a.upd.relaunch()
}

// watchUpdates checks a while after opening and every 12 hours after,
// unless the settings say not to.
func (a *application) watchUpdates() {
	if !a.upd.enabled {
		return
	}
	a.spawn(func() {
		time.Sleep(10 * time.Second)
		for {
			a.post(func() {
				defer a.publishUI()

				if a.set.AutoUpdate {
					a.checkUpdate(false)
				}
			})
			time.Sleep(12 * time.Hour)
		}
	})
}

// updateError says why, for people.
func updateError(err error) string {
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return lang.T("连接 GitHub 超时")
	case strings.Contains(err.Error(), "404"):
		return lang.T("GitHub 上的最新版本还没有更新包")
	}
	return lang.T("连不上 GitHub，看看网络或系统代理")
}

// noteLines puts the Markdown release notes in a few lines of plain text:
// no headings or emphasis, items as bullets, the rest cut.
func noteLines(md string, max int) []string {
	var out []string
	for _, line := range strings.Split(md, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		for _, bullet := range []string{"- ", "* "} {
			if rest, ok := strings.CutPrefix(line, bullet); ok {
				line = "· " + rest
			}
		}
		out = append(out, strings.NewReplacer("**", "", "`", "").Replace(line))
	}
	if max > 0 && len(out) > max {
		out = append(out[:max-1], "…")
	}
	return out
}

// appVersion is the version of mygo.json, which go build leaves out.
func appVersion() string {
	if v := mygo.App.Version(); v != "" {
		return v
	}
	return lang.T("开发版")
}

// openAbout shows the settings' 关于 page, where updating is.
func (a *application) openAbout() {
	defer a.publishUI()
	if a.indList || a.indDialog {
		return
	}
	if !a.dialog {
		a.openSettings()
	}
	for i, pg := range settingsPages {
		if pg.label == "关于" {
			a.page = i
		}
	}
}

// aboutPage is the version and updating.
func (a *application) aboutPage(t *ui.Theme, k palette) {
	u := &a.upd
	section(t, "OpenBar")
	infoRow(t, lang.F("版本 %s", appVersion()), lang.T("照着 TradingView 做的 K 线图，行情来自 Binance、Bybit、MEXC、Bitget、Hyperliquid、Bitstamp、Yahoo，以及 Yahoo 不可用时的新浪 / Naver / Cboe 备用源。和 TradingView、Binance、Bybit、MEXC、Bitget、Hyperliquid、Bitstamp、Yahoo 都没有关系，也不构成任何投资建议"), func() {
		ui.Link("GitHub", "https://github.com/margbug01/OpenBar")
	})
	section(t, "更新")
	type updateInfo struct {
		stage    updateStage
		progress float64
		checked  time.Time
		err      string
		found    *release
	}
	ui.DynamicOn(modelValue(a, func() updateInfo { return updateInfo{u.stage, u.progress, u.checked, u.err, u.found} }).Get, func(updateInfo) {
		switch {
		case !u.enabled:
			infoRow(t, lang.T("这一份不能自己更新"), lang.T("自己编译的，或者放在没有写入权限的地方（比如还在 dmg 里）。新版本到 GitHub 下载"), func() {
				ui.Link(lang.T("打开下载页"), releasesPage)
			})
		case u.stage == updateAvailable:
			infoRow(t, lang.F("有新版本 %s", u.found.Version), lang.F("当前 %s，更新时 OpenBar 会重新打开一下", appVersion()), func() {
				ui.PrimaryButton(lang.T("更新并重启")).Key("install-update").Style(s.MinWidth(96)).OnClick(func() {
					a.installUpdate()
				})
			})
			if lines := noteLines(u.found.Notes, 8); len(lines) > 0 {
				ui.Column().Style(s.Width(s.Fill), s.Gap(4), s.Padding(0, 0, 8, 0)).Children(func() {
					for _, line := range lines {
						ui.Text(line).Style(s.FontSize(12), s.TextColor(t.TextMuted))
					}
				})
			}
		case u.stage == updateDownloading:
			infoRow(t, lang.F("正在下载 %s", u.found.Version), lang.F("%d%%，装好会自己重新打开", int(u.progress*100)), func() {
				ui.ProgressBar(u.progress).Style(s.Width(160))
			})
		case u.stage == updateReady:
			infoRow(t, lang.F("%s 已经装好", u.found.Version), lang.T("重新打开 OpenBar 后生效"), func() {
				ui.PrimaryButton(lang.T("立即重启")).Key("restart-update").Style(s.MinWidth(96)).OnClick(func() {
					a.restartForUpdate()
				})
			})
		default: // not asked, up to date, asking
			title, desc := lang.T("检查新版本"), lang.T("还没检查过")
			if u.latest {
				now := time.Now()
				at := u.checked.Format("15:04")
				if y, m, d := u.checked.Date(); y != now.Year() || m != now.Month() || d != now.Day() {
					at = u.checked.Format("01-02 15:04")
				}
				title, desc = lang.T("已是最新版本"), lang.F("%s 检查过", at)
			}
			infoRow(t, title, desc, func() {
				label := "检查更新"
				if u.stage == updateChecking {
					label = "检查中…"
				}
				ui.Button(lang.T(label)).Key("check-update").Disabled(u.stage == updateChecking).OnClick(func() {
					a.checkUpdate(true)
				})
			})
		}
		if u.err != "" {
			ui.Text(u.err).Style(s.FontSize(12), s.TextColor(k.down), s.Padding(0, 0, 8, 0)).Tooltip(u.detail)
		}
	})
	if u.enabled {
		// Kept at once, whatever 确认 or 取消 do to the chart's settings.
		a.checkRow(&a.set.AutoUpdate, "自动检查更新", func() {
			ui.Text(lang.T("打开时和之后每 12 小时问一次 GitHub，只提示，不自己装")).Style(s.FontSize(12), s.TextColor(t.TextMuted))
		}, func() {
			a.save()
			if a.set.AutoUpdate {
				a.checkUpdate(false)
			}
		})
	}
}

// infoRow is a line of what is, with what it says below it and the controls
// on the right.
func infoRow(t *ui.Theme, title, desc string, controls func()) {
	ui.Row().Style(s.Width(s.Fill), s.MinHeight(52), s.Gap(16), s.Align(s.Center)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(3)).Children(func() {
			ui.Text(title).Style(s.FontSize(13))
			if desc != "" {
				ui.Text(desc).Style(s.FontSize(12), s.TextColor(t.TextMuted))
			}
		})
		if controls != nil {
			ui.Row().Style(s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(controls)
		}
	})
}

// updateBadge sits beside the gear when there is a new version, and opens
// the 关于 page.
func (a *application) updateBadge(t *ui.Theme, k palette) {
	u := &a.upd
	if u.found == nil || u.stage != updateAvailable && u.stage != updateDownloading && u.stage != updateReady {
		return
	}
	text := lang.F("新版本 %s", u.found.Version)
	b := ui.ButtonBase().Key("update-badge").Style(s.Height(26), s.Padding(0, 10), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.Radius(13), s.Cursor(s.CursorPointer), s.Background(k.chosen)).Label(text).Tooltip(lang.T("打开设置 › 关于，更新 OpenBar"))
	b.Style(s.Hover(s.Background(k.hover)))
	b.Children(func() {
		ui.Text(text).Style(s.FontSize(12), s.FontWeight(500), s.TextColor(k.accent), s.SingleLine(true))
	}).OnClick(func() {
		a.openAbout()
	})
}
