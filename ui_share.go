package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	_ "golang.org/x/image/webp"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

const (
	shareDownloadURL = projectURL

	shareCardWidth        = 360
	sharePosterWidth      = 324
	sharePosterDefaultH   = 454
	sharePosterMinHeight  = 182 // ~16:9 landscape artwork
	sharePosterMaxHeight  = 576 // ~9:16 tall vertical poster
	shareCardMovieChrome  = 160 // top/bottom padding + divider + footer
	shareCardSeriesChrome = 190 // top/bottom padding + progress row + divider + footer
	shareCardScale        = 2

	shareBrandRole = "移动播放器"
	shareSlogan    = "媒体库、多源与弹幕，随手畅看"
	shareSubline   = "iOS · Android 原生体验 · 开源免费"
	shareQRHint    = "扫码下载"
)

var iconShareSVG = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><path d="M12 4.5v10.5M8 8.5l4-4 4 4" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/><path d="M5.5 13.5v4.2A1.8 1.8 0 0 0 7.3 19.5h9.4a1.8 1.8 0 0 0 1.8-1.8v-4.2" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"/></svg>`))

type shareState struct {
	open    bool
	busy    bool
	title   string
	picURL  string
	episode string
	preview ui.ImageSource
	png     []byte
	cardW   int
	cardH   int
	err     string
	notice  string
	copied  bool
	cancel  context.CancelFunc
	gen     uint64
}

type shareCardSpec struct {
	title    string
	episode  string
	poster   ui.ImageSource
	posterH  int
	dominant color.RGBA
	qr       ui.ImageSource
}

var (
	shareQROnce   sync.Once
	shareQRBitmap ui.ImageSource
	shareQRErr    error
)

func cachedShareQRBitmap() (ui.ImageSource, error) {
	shareQROnce.Do(func() {
		img, err := renderQRImage(
			shareDownloadURL,
			256,
			1,
			color.RGBA{R: 19, G: 19, B: 22, A: 255},
			color.RGBA{R: 255, G: 255, B: 255, A: 255},
		)
		if err != nil {
			shareQRErr = err
			return
		}
		shareQRBitmap = ui.NewBitmap(img)
	})
	return shareQRBitmap, shareQRErr
}

func detailIsMultiEpisode(detail catalog.Detail) bool {
	for _, src := range detail.Sources {
		if len(src.Episodes) > 1 {
			return true
		}
	}
	return false
}

func formatShareEpisode(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if n, err := strconv.Atoi(episodeChipLabel(s)); err == nil && n > 0 {
		return fmt.Sprintf("第 %d 集", n)
	}
	switch strings.ToUpper(s) {
	case "正片", "全集", "完整版", "HD", "BD", "TC", "TS", "抢先版", "蓝光", "超清", "高清", "1080P", "4K":
		return ""
	}
	return s
}

func detailShareEpisodeLabel(d *detailState) string {
	if d == nil || !d.hasResume {
		return ""
	}
	if d.resume.Position <= 0 && d.resume.Duration <= 0 && strings.TrimSpace(d.resume.Episode) == "" {
		return ""
	}
	if len(d.detail.Sources) > 0 {
		if !detailIsMultiEpisode(d.detail) {
			return ""
		}
		return formatShareEpisode(d.resume.Episode)
	}
	label := formatShareEpisode(d.resume.Episode)
	if !strings.HasPrefix(label, "第 ") {
		return ""
	}
	return label
}

func shareCircleControl(size float32, label string) ui.Element {
	hitSize := max(size, 44)
	pressed := ui.NewSignal(false)
	hit := ui.Column().Style(
		style.Width(hitSize), style.Height(hitSize), style.NoShrink(true),
		style.Align(style.Center), style.Justify(style.Center),
	).Role(ui.RoleButton).Label(label)
	hit.OnPress(func(down bool) { pressed.Set(down) })
	hit.Children(func() {
		ui.Column().Style(
			style.Width(size), style.Height(size), style.NoShrink(true),
			style.Align(style.Center), style.Justify(style.Center),
			style.Background(func() style.Color {
				if pressed.Get() {
					return colAccentBrd
				}
				return colBackBtnBG
			}),
			style.BorderWidth(1),
			style.BorderColor(func() style.Color {
				if pressed.Get() {
					return colAccent
				}
				return colBackBtnBd
			}),
			style.Radius(size/2),
		).PassThrough(true).Children(func() {
			ui.Icon(iconShareSVG).Style(style.Width(17), style.Height(17), style.TextColor(colText)).PassThrough(true)
		})
	})
	return hit
}

func (s *shell) openDetailShare() {
	d := s.detail
	if d == nil {
		return
	}
	title := strings.TrimSpace(d.detail.Name)
	if title == "" {
		title = strings.TrimSpace(d.hint)
	}
	if title == "" {
		return
	}
	pic := strings.TrimSpace(d.detail.Pic)
	if pic == "" {
		pic = strings.TrimSpace(d.coverHint)
	}
	s.openShareCard(title, pic, detailShareEpisodeLabel(d), nil)
}

func (s *shell) openShareCard(title, picURL, episode string, customFetch func(context.Context) ([]byte, error)) {
	title = strings.TrimSpace(title)
	picURL = strings.TrimSpace(picURL)
	episode = strings.TrimSpace(episode)

	st := &s.share
	if st.cancel != nil {
		st.cancel()
	}
	st.gen++
	gen := st.gen
	st.open = true
	st.busy = true
	st.title = title
	st.picURL = picURL
	st.episode = episode
	st.preview = nil
	st.png = nil
	st.cardW = shareCardWidth
	st.cardH = shareCardHeightFor(sharePosterDefaultH, episode != "")
	st.err = ""
	st.notice = ""
	st.copied = false

	fetchPoster := s.fetchSharePoster
	if fetchPoster == nil {
		fetchPoster = func(ctx context.Context, raw string) (image.Image, error) {
			if customFetch != nil {
				if data, err := customFetch(ctx); err == nil && len(data) > 0 {
					if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
						return img, nil
					}
				}
			}
			return fetchSharePosterImage(ctx, raw)
		}
	}

	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	st.cancel = cancel
	go logging.Guard("fetchSharePoster", func() {
		qrBmp, err := cachedShareQRBitmap()
		if err != nil {
			s.postUI(c, func() {
				if !s.share.open || s.share.gen != gen {
					return
				}
				s.share.busy = false
				s.share.err = "生成分享卡片失败：" + err.Error()
			})
			return
		}
		var posterImg image.Image
		if picURL != "" {
			if img, err := fetchPoster(ctx, picURL); err == nil {
				posterImg = img
			}
		}
		if ctx.Err() != nil {
			return
		}
		posterH := sharePosterHeight(posterImg)
		spec := shareCardSpec{
			title:    title,
			episode:  episode,
			posterH:  posterH,
			dominant: extractPosterDominantRGB(posterImg),
			qr:       qrBmp,
		}
		if posterImg != nil {
			spec.poster = ui.NewBitmap(posterImg)
		}
		// ui.Render shares MyGo's UI/reactive runtime with the window and must
		// run on the UI thread between frames, never concurrently with a frame.
		s.postUI(c, func() {
			if !s.share.open || s.share.gen != gen || ctx.Err() != nil {
				return
			}
			rgba := renderShareCardRGBA(spec)
			s.share.preview = ui.NewBitmap(rgba)
			s.share.cardW = rgba.Bounds().Dx() / shareCardScale
			s.share.cardH = rgba.Bounds().Dy() / shareCardScale
			go logging.Guard("encodeSharePNG", func() {
				var buf bytes.Buffer
				encErr := png.Encode(&buf, rgba)
				if ctx.Err() != nil {
					return
				}
				pngBytes := buf.Bytes()
				s.postUI(c, func() {
					if !s.share.open || s.share.gen != gen {
						return
					}
					s.share.busy = false
					if encErr != nil {
						s.share.err = "生成分享卡片失败：" + encErr.Error()
						return
					}
					s.share.png = pngBytes
					s.share.err = ""
				})
			})
		})
	})
}

func (s *shell) closeShareDialog() {
	if s.share.cancel != nil {
		s.share.cancel()
	}
	gen := s.share.gen + 1
	s.share = shareState{gen: gen}
}

func sharePosterHeight(img image.Image) int {
	if img == nil {
		return sharePosterDefaultH
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return sharePosterDefaultH
	}
	natural := int(math.Round(float64(sharePosterWidth) * float64(h) / float64(w)))
	return min(sharePosterMaxHeight, max(sharePosterMinHeight, natural))
}

func shareCardHeightFor(posterH int, hasEpisode bool) int {
	if hasEpisode {
		return posterH + shareCardSeriesChrome
	}
	return posterH + shareCardMovieChrome
}

func fetchSharePosterImage(ctx context.Context, raw string) (image.Image, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("海报地址为空")
	}
	if path := posters.posterDiskPath(raw); path != "" {
		if data := readPosterFile(path, posterBodyLimit); len(data) > 0 {
			if img, _, err := image.Decode(bytes.NewReader(data)); err == nil {
				return img, nil
			}
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	data, _, err := posters.fetchPosterBytes(raw, posterBodyLimit)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil && doubanPublicPoster.MatchString(raw) &&
		strings.HasPrefix(http.DetectContentType(data), "text/html") {
		alt := strings.Replace(raw, "img9.", "img3.", 1)
		if data, _, err = posters.fetchPosterBytes(alt, posterBodyLimit); err == nil {
			img, _, err = image.Decode(bytes.NewReader(data))
		}
	}
	if err != nil {
		return nil, err
	}
	return img, nil
}

// extractPosterDominantRGB computes a saturation-weighted average color for
// Scheme A's restrained dark ambient glow.
func extractPosterDominantRGB(img image.Image) color.RGBA {
	fallback := color.RGBA{R: 44, G: 92, B: 138, A: 255}
	if img == nil {
		return fallback
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return fallback
	}
	const cols, rows = 24, 36
	var rSum, gSum, bSum, wSum float64
	for ry := 0; ry < rows; ry++ {
		y := b.Min.Y + (ry*h)/rows
		for rx := 0; rx < cols; rx++ {
			x := b.Min.X + (rx*w)/cols
			cr, cg, cb, ca := img.At(x, y).RGBA()
			if ca == 0 {
				continue
			}
			pr := float64(cr>>8) / 255.0
			pg := float64(cg>>8) / 255.0
			pb := float64(cb>>8) / 255.0
			hi := max(pr, max(pg, pb))
			lo := min(pr, min(pg, pb))
			sat := 0.0
			if hi > 0 {
				sat = (hi - lo) / hi
			}
			weight := 0.35 + sat*1.6
			rSum += pr * 255.0 * weight
			gSum += pg * 255.0 * weight
			bSum += pb * 255.0 * weight
			wSum += weight
		}
	}
	if wSum == 0 {
		return fallback
	}
	return color.RGBA{
		R: uint8(min(255, max(0, int(rSum/wSum+0.5)))),
		G: uint8(min(255, max(0, int(gSum/wSum+0.5)))),
		B: uint8(min(255, max(0, int(bSum/wSum+0.5)))),
		A: 255,
	}
}

func renderShareCardRGBA(spec shareCardSpec) *image.RGBA {
	posterH := spec.posterH
	if posterH <= 0 {
		posterH = sharePosterDefaultH
	}
	h := shareCardHeightFor(posterH, spec.episode != "")
	return ui.Render(func() {
		renderShareCardView(spec)
	}, shareCardWidth, h, shareCardScale)
}

func buildShareCard(title, episode string, posterImg image.Image) (*image.RGBA, []byte, error) {
	qrBmp, err := cachedShareQRBitmap()
	if err != nil {
		return nil, nil, err
	}
	posterH := sharePosterHeight(posterImg)
	spec := shareCardSpec{
		title:    strings.TrimSpace(title),
		episode:  strings.TrimSpace(episode),
		posterH:  posterH,
		dominant: extractPosterDominantRGB(posterImg),
		qr:       qrBmp,
	}
	if posterImg != nil {
		spec.poster = ui.NewBitmap(posterImg)
	}
	rgba := renderShareCardRGBA(spec)
	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return nil, nil, err
	}
	return rgba, buf.Bytes(), nil
}

// renderShareCardView lays out Scheme A (暗夜影院) + Copy A2 (清爽实用),
// matching xiaomu-desktop's share card style identically.
func renderShareCardView(spec shareCardSpec) {
	posterH := spec.posterH
	if posterH <= 0 {
		posterH = sharePosterDefaultH
	}
	h := float32(shareCardHeightFor(posterH, spec.episode != ""))
	card := ui.Box().Style(
		style.Width(shareCardWidth), style.Height(h),
		style.Overflow(style.Clip),
		style.Background(style.RGB(18, 18, 22)),
	)

	card.Children(func() {
		// Ambient glow sampled from the poster's dominant color.
		ui.Box().Style(
			style.Position(style.Absolute),
			style.Top(-30), style.Left(-30), style.Right(-30), style.Bottom(-30),
			ui.GradientFill(ui.RadialGradient{
				Center: ui.Point{X: 0.5, Y: 0.24},
				Radius: 270,
				Oklab:  true,
				Stops: []ui.GradientStop{
					{Color: style.RGBA(spec.dominant.R, spec.dominant.G, spec.dominant.B, 0.36), At: 0},
					{Color: style.RGBA(spec.dominant.R, spec.dominant.G, spec.dominant.B, 0.08), At: 0.56},
					{Color: style.Transparent, At: 1},
				},
			}),
		).PassThrough(true)

		ui.Column().Style(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Padding(18, 18, 20, 18),
		).Children(func() {
			posterShell := ui.Box().Style(
				style.Width(sharePosterWidth), style.Height(float32(posterH)),
				style.NoShrink(true), style.Radius(12), style.Overflow(style.Clip),
				style.Background(style.RGB(27, 28, 34)),
				style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.10)),
				style.Shadow(style.BoxShadow{X: 0, Y: 14, Blur: 34, Spread: 0, Color: style.RGBA(0, 0, 0, 0.55)}),
			)
			posterShell.Children(func() {
				if spec.poster != nil {
					p := spec.poster
					ui.Image(func() ui.ImageSource { return p }).Fit(ui.Cover).Style(style.Width(style.Fill), style.Height(style.Fill))
				} else {
					renderShareFallbackPoster(spec.title, spec.dominant)
				}
			})

			if spec.episode != "" {
				ui.Row().Style(
					style.Width(style.Fill), style.Padding(14, 2, 0, 2),
					style.Gap(8), style.Align(style.Center),
				).Children(func() {
					ui.Box().Style(
						style.Width(7), style.Height(7), style.Radius(3.5), style.NoShrink(true),
						style.Background(style.RGB(255, 90, 64)),
						style.Shadow(style.BoxShadow{X: 0, Y: 0, Blur: 10, Spread: 0, Color: style.RGBA(255, 90, 64, 0.72)}),
					)
					ui.Row().Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						ui.Text("追到").Style(style.FontSize(13), style.TextColor(style.RGBA(243, 239, 231, 0.56)), style.SingleLine(true))
						ui.Text(spec.episode).Style(style.FontSize(13), style.FontWeight(style.Bold), style.TextColor(style.RGB(243, 239, 231)), style.SingleLine(true))
					})
					ui.Box().Style(
						style.Grow(1), style.Basis(0), style.Height(1), style.Margin(0, 0, 0, 6),
						ui.GradientFill(ui.LinearGradient{
							Angle: 90,
							Stops: []ui.GradientStop{
								{Color: style.RGBA(255, 255, 255, 0.12), At: 0},
								{Color: style.Transparent, At: 1},
							},
						}),
					)
				})
				shareDividerLine(13, 15)
			} else {
				shareDividerLine(16, 16)
			}

			// Brand recommendation + scannable QR code footer.
			ui.Row().Style(
				style.Width(style.Fill), style.Padding(0, 2, 0, 2),
				style.Gap(14), style.Align(style.Center),
			).Children(func() {
				ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(5)).Children(func() {
					ui.Row().Style(style.Gap(7), style.Align(style.Center)).Children(func() {
						if logo := logoImage(); logo != nil {
							ui.Box().Style(
								style.Width(22), style.Height(22), style.Radius(5.5),
								style.Overflow(style.Clip), style.NoShrink(true),
								style.Shadow(style.BoxShadow{X: 0, Y: 2, Blur: 6, Spread: 0, Color: style.RGBA(0, 0, 0, 0.35)}),
							).Children(func() {
								ui.Image(func() ui.ImageSource { return logo }).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
							})
						}
						ui.Text("小幕").Style(style.FontSize(15.5), style.FontWeight(style.Bold), style.TextColor(style.RGB(243, 239, 231)), style.SingleLine(true))
						ui.Text("·").Style(style.FontSize(12), style.TextColor(style.RGBA(243, 239, 231, 0.26)), style.SingleLine(true))
						ui.Text(shareBrandRole).Style(style.FontSize(11.5), style.TextColor(style.RGBA(243, 239, 231, 0.54)), style.SingleLine(true))
					})
					ui.Text(shareSlogan).Style(style.FontSize(12.2), style.TextColor(style.RGBA(243, 239, 231, 0.86)), style.SingleLine(true), style.Margin(3, 0, 0, 0))
					ui.Text(shareSubline).Style(style.FontSize(10.5), style.TextColor(style.RGBA(243, 239, 231, 0.44)), style.SingleLine(true))
				})

				ui.Column().Style(style.Align(style.Center), style.Gap(5), style.NoShrink(true)).Children(func() {
					ui.Box().Style(
						style.Width(68), style.Height(68), style.Padding(4), style.Radius(9),
						style.Background(style.RGB(255, 255, 255)),
						style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: 0, Color: style.RGBA(0, 0, 0, 0.36)}),
					).Children(func() {
						if spec.qr != nil {
							qr := spec.qr
							ui.Image(func() ui.ImageSource { return qr }).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
						}
					})
					ui.Text(shareQRHint).Style(style.FontSize(9.5), style.TextColor(style.RGBA(243, 239, 231, 0.48)), style.SingleLine(true))
				})
			})
		})
	})
}

func shareDividerLine(top, bottom float32) {
	ui.Box().Style(
		style.Width(style.Fill), style.Height(1), style.Margin(top, 0, bottom, 0),
		ui.GradientFill(ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: style.RGBA(255, 255, 255, 0.10), At: 0},
				{Color: style.RGBA(255, 255, 255, 0.03), At: 0.72},
				{Color: style.Transparent, At: 1},
			},
		}),
	)
}

func renderShareFallbackPoster(title string, dominant color.RGBA) {
	ui.Box().Style(
		style.Width(style.Fill), style.Height(style.Fill),
		ui.GradientFill(ui.LinearGradient{
			Angle: 180,
			Oklab: true,
			Stops: []ui.GradientStop{
				{Color: style.RGB(24, 34, 48), At: 0},
				{Color: style.RGBA(dominant.R, dominant.G, dominant.B, 0.42), At: 0.48},
				{Color: style.RGB(14, 16, 22), At: 1},
			},
		}),
	).Children(func() {
		ui.Column().Style(
			style.Width(style.Fill), style.Height(style.Fill),
			style.Padding(32), style.Gap(18),
			style.Align(style.Center), style.Justify(style.Center),
		).Children(func() {
			if logo := logoImage(); logo != nil {
				ui.Box().Style(
					style.Width(52), style.Height(52), style.Radius(13),
					style.Overflow(style.Clip), ui.LiveOpacity(0.88),
				).Children(func() {
					ui.Image(func() ui.ImageSource { return logo }).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
				})
			}
			if title != "" {
				ui.Text(title).Style(style.FontSize(26), style.FontWeight(style.Bold), style.TextColor(style.RGB(243, 239, 231)), style.TextAlign(style.Center))
			}
		})
	})
}

func (s *shell) shareModal() {
	if !s.share.open {
		return
	}
	c := ui.Current()
	size := c.Size().Peek()
	insets := c.SafeArea().Peek()
	st := &s.share

	availW := max(float32(260), size.Width-insets.Left-insets.Right-32)
	availH := max(float32(280), size.Height-insets.Top-insets.Bottom-24)
	panelW := min(float32(360), availW)
	panelMaxH := availH

	cardW := float32(st.cardW)
	cardH := float32(st.cardH)
	if cardW <= 0 {
		cardW = shareCardWidth
	}
	if cardH <= 0 {
		cardH = float32(shareCardHeightFor(sharePosterDefaultH, false))
	}
	previewMaxW := max(float32(160), panelW-36)
	previewMaxH := max(float32(140), panelMaxH-152)
	scale := min(previewMaxW/cardW, previewMaxH/cardH)
	if scale > 1 {
		scale = 1
	}
	prevW := cardW * scale
	prevH := cardH * scale

	ui.Box().Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
		style.Background(style.RGBA(4, 4, 12, 0.56)),
	).OnClick(s.action(func() {
		s.closeShareDialog()
	}))

	ui.Column().Style(
		style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0),
		style.Padding(insets.Top+12, insets.Right+16, insets.Bottom+12, insets.Left+16),
		style.Align(style.Center), style.Justify(style.Center),
	).PassThrough(true).Children(func() {
		panel := ui.Column().Style(
			style.Width(panelW), style.MaxHeight(panelMaxH),
			style.Padding(18), style.Gap(12), style.Radius(22),
			ui.GradientFill(sheetGradient),
			style.BorderWidth(1), style.BorderColor(colSheetBrd),
			style.Shadow(style.BoxShadow{X: 0, Y: 18, Blur: 42, Spread: 0, Color: style.RGBA(0, 0, 0, 0.55)}),
		).Role(ui.RoleGroup).Label("分享卡片")
		panel.Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(8)).Children(func() {
				ui.Text("分享卡片").Style(style.FontSize(16), style.FontWeight(style.Bold), style.TextColor(colText), style.Grow(1), style.Basis(0))
				ui.Text("✕").Style(style.FontSize(16), style.TextColor(colMuted), style.Padding(4, 6)).Role(ui.RoleButton).Label("关闭分享").OnClick(s.action(func() {
					s.closeShareDialog()
				}))
			})

			ui.Row().Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
				frame := ui.Box().Style(
					style.Width(prevW), style.Height(prevH), style.Radius(14), style.Overflow(style.Clip),
					style.Background(style.RGB(18, 18, 22)),
					style.BorderWidth(1), style.BorderColor(style.RGBA(255, 255, 255, 0.10)),
					style.Shadow(style.BoxShadow{X: 0, Y: 12, Blur: 28, Spread: 0, Color: style.RGBA(0, 0, 0, 0.45)}),
				)
				frame.Children(func() {
					if st.preview != nil {
						bmp := st.preview
						ui.Image(func() ui.ImageSource { return bmp }).Fit(ui.Contain).Style(style.Width(style.Fill), style.Height(style.Fill))
						return
					}
					ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
						msg := "未能生成卡片预览"
						if st.busy {
							msg = "正在生成分享卡片…"
						}
						ui.Text(msg).Style(style.FontSize(12.5), style.TextColor(colMuted))
					})
				})
			})

			if st.err != "" {
				ui.Text(st.err).Style(style.FontSize(12), style.TextColor(colAccentLt))
			} else if st.notice != "" {
				ui.Text(st.notice).Style(style.FontSize(12), style.TextColor(colMuted))
			}

			ready := len(st.png) > 0 && !st.busy
			ui.Row().Style(style.Width(style.Fill), style.Gap(10), style.Align(style.Center)).Children(func() {
				copyLabel := "复制图片"
				if st.copied {
					copyLabel = "已复制图片"
				}
				copyBtn := ui.Row().Style(
					style.Grow(1), style.Basis(0), style.Height(40),
					style.Align(style.Center), style.Justify(style.Center),
					style.Background(colFlat2), style.BorderWidth(1), style.BorderColor(colLine),
					style.Radius(999),
				).Role(ui.RoleButton).Label(copyLabel).Disabled(!ready)
				copyBtn.Children(func() {
					ui.Text(copyLabel).Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(colText), style.SingleLine(true))
				})
				copyBtn.OnClick(s.action(func() { s.copyShareCard() }))

				shareBtn := ui.Row().Style(
					style.Grow(1), style.Basis(0), style.Height(40),
					style.Align(style.Center), style.Justify(style.Center),
					style.Background(colAccent), style.Radius(999),
				).Role(ui.RoleButton).Label("分享图片").Disabled(!ready)
				shareBtn.Children(func() {
					ui.Text("分享图片").Style(style.FontSize(14), style.FontWeight(style.Bold), style.TextColor(colAccentText), style.SingleLine(true))
				})
				shareBtn.OnClick(s.action(func() { s.shareCardFile() }))
			})
		})
	})
}

func (s *shell) copyShareCard() {
	if len(s.share.png) == 0 {
		return
	}
	s.share.err = ""
	copyFn := s.copyShareImage
	if copyFn == nil {
		copyFn = mygo.Clipboard.WriteImage
	}
	if err := copyFn(s.share.png); err != nil {
		s.share.copied = false
		s.share.notice = ""
		s.share.err = "复制图片失败：" + err.Error()
		return
	}
	s.share.copied = true
	s.share.notice = "已复制到剪贴板，可直接粘贴发送"
}

func (s *shell) shareCardFile() {
	if len(s.share.png) == 0 {
		return
	}
	s.share.err = ""
	cacheDir, err := mygo.App.Path(mygo.PathCache)
	if err != nil || strings.TrimSpace(cacheDir) == "" {
		cacheDir = os.TempDir()
	}
	dir := filepath.Join(cacheDir, "share")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		s.share.err = "准备分享文件失败：" + err.Error()
		return
	}
	path := filepath.Join(dir, shareDefaultFilename(s.share.title))
	if err := os.WriteFile(path, s.share.png, 0o644); err != nil {
		s.share.err = "写入分享图片失败：" + err.Error()
		return
	}
	shareFn := s.shareFiles
	if shareFn == nil {
		shareFn = mygo.Share
	}
	if err := shareFn(mygo.ShareOptions{Files: []string{path}}); err != nil {
		s.share.notice = ""
		s.share.err = "拉起系统分享失败：" + err.Error()
		return
	}
	s.share.notice = "已打开系统分享"
}

func shareDefaultFilename(title string) string {
	clean := sanitizeShareFilename(title)
	if clean == "" {
		return "小幕-分享卡片.png"
	}
	return "小幕-" + clean + ".png"
}

func sanitizeShareFilename(name string) string {
	var b strings.Builder
	prevSpace := false
	for _, r := range strings.TrimSpace(name) {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|', '\n', '\r', '\t':
			if !prevSpace {
				b.WriteByte('-')
				prevSpace = true
			}
		default:
			if r < 0x20 {
				continue
			}
			b.WriteRune(r)
			prevSpace = false
		}
	}
	return strings.Trim(b.String(), " .-_")
}
