// Pure view-model helpers for the home page: card assembly, empty
// states and human failure wording. No ui imports here so the logic
// is unit-testable without a window (ui_home.go renders these).
package main

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/iptv"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// progressFraction is the watched fraction in [0,1]; 0 when the
// duration is unknown (the bar then renders empty, like the
// desktop's Duration>0 guard).
func progressFraction(position, duration float64) float64 {
	if duration <= 0 || position <= 0 {
		return 0
	}
	if position >= duration {
		return 1
	}
	return position / duration
}

// cwCard is one continue-watching card (prototype final rules: 16:9
// still on top, title / episode / progress bar below, no percentage
// text). The identity fields reopen the exact site/episode on tap.
type cwCard struct {
	Title    string
	Episode  string // "看到第3集" style, "" when unknown
	Pic      string
	Progress float64

	ConfigID    int64
	SiteKey     string
	EntryKey    string
	VideoID     string
	Line        string
	EpisodeName string
	Position    float64
}

func cwCards(history []store.History) []cwCard {
	cards := make([]cwCard, 0, len(history))
	for _, h := range history {
		cards = append(cards, cwCard{
			Title:       h.Name,
			Episode:     episodeLine(h.Episode),
			Pic:         h.Pic,
			Progress:    progressFraction(h.Position, h.Duration),
			ConfigID:    h.ConfigID,
			SiteKey:     h.SiteKey,
			EntryKey:    h.EntryKey,
			VideoID:     h.VideoID,
			Line:        h.Line,
			EpisodeName: h.Episode,
			Position:    h.Position,
		})
	}
	return cards
}

// episodeLine renders the resume episode the way the prototype does
// ("看到第3集"). Site episode names arrive in many shapes ("第3集",
// "03", "EP3"); a bare number gets the 第…集 frame, anything else is
// shown as-is after 看到.
func episodeLine(episode string) string {
	ep := strings.TrimSpace(episode)
	if ep == "" {
		return ""
	}
	if isAllDigits(ep) {
		return "看到第" + strings.TrimLeft(ep, "0") + "集"
	}
	return "看到" + ep
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// showContinueSection: an empty resume list hides the whole section
// and pulls 实时热门 to the top (prototype final rule — no guide
// card, no padding to a fixed count).
func showContinueSection(cards []cwCard) bool { return len(cards) > 0 }

// hotCard is one 实时热门 poster cell: rounded poster only, title and
// episode count below on the background, no genre label, no border
// or shadow (prototype poster rules).
type hotCard struct {
	Title string
	Meta  string // episode count only, "" when none
	Cover string
}

func hotCards(subjects []douban.Subject) []hotCard {
	cards := make([]hotCard, 0, len(subjects))
	for _, s := range subjects {
		cards = append(cards, hotCard{Title: s.Title, Meta: hotMeta(s), Cover: s.Cover})
	}
	return cards
}

// hotMeta shows the episode count only (prototype rule: no ratings
// or genre labels under posters); no count means no second line.
func hotMeta(s douban.Subject) string {
	return strings.TrimSpace(s.Episodes)
}

// searchGroup is one site's slice of a SearchAll stream: either its
// videos or its normalized failure, rendered under the site's name.
type searchGroup struct {
	Site    string
	Entry   library.Entry
	Latency time.Duration // the site's response time (search 测速）
	Videos  []searchVideo
	Failure string // human wording, "" on success
	Timeout bool   // failure was the timeout class (status line count)
}

type searchVideo struct {
	Title   string
	Remarks string
	Pic     string
	VideoID string
}

func searchGroupOf(r library.SiteResult) searchGroup {
	g := searchGroup{Site: r.Entry.Label(), Entry: r.Entry, Latency: r.Duration}
	if r.Failure != nil {
		g.Failure = failureText(r.Failure)
		g.Timeout = r.Failure.Class == library.ClassTimeout
		return g
	}
	for _, v := range r.Page.Videos {
		g.Videos = append(g.Videos, searchVideo{Title: v.Name, Remarks: v.Remarks, Pic: v.Pic, VideoID: string(v.ID)})
	}
	return g
}

// titleSource is one site's offer of one title in the grouped
// search results: tap opens the detail page on that source, with
// the whole group available for in-detail source switching.
type titleSource struct {
	Entry   library.Entry
	VideoID string
	Label   string // site label
	Remarks string
	Latency time.Duration
	Fastest bool
}

// titleGroup is one title with every source that returned it
// (prototype search: 一个片名 N 个源 → N 行源，延迟测速 ms + 最快）.
type titleGroup struct {
	Title   string
	Pic     string
	Sources []titleSource
}

// titleGroupsOf regroups the per-site search stream by normalized
// title, sources sorted fastest first with the fastest marked.
// Failed sites keep their own failure lines (the view renders them
// below the groups). Title order follows first appearance.
func titleGroupsOf(groups []searchGroup) []titleGroup {
	var order []string
	byKey := map[string]*titleGroup{}
	for _, g := range groups {
		if g.Failure != "" {
			continue
		}
		for _, v := range g.Videos {
			key := store.NameKey(v.Title)
			tg, ok := byKey[key]
			if !ok {
				tg = &titleGroup{Title: v.Title, Pic: v.Pic}
				byKey[key] = tg
				order = append(order, key)
			}
			if tg.Pic == "" {
				tg.Pic = v.Pic
			}
			tg.Sources = append(tg.Sources, titleSource{
				Entry: g.Entry, VideoID: v.VideoID, Label: g.Site,
				Remarks: v.Remarks, Latency: g.Latency,
			})
		}
	}
	out := make([]titleGroup, 0, len(order))
	for _, key := range order {
		tg := byKey[key]
		sort.SliceStable(tg.Sources, func(i, j int) bool {
			return tg.Sources[i].Latency < tg.Sources[j].Latency
		})
		if len(tg.Sources) > 1 {
			tg.Sources[0].Fastest = true
		}
		out = append(out, *tg)
	}
	return out
}

// latencyText renders a search latency the way the prototype does
// ("123ms"); unknown (0) renders nothing.
func latencyText(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return fmt.Sprintf("%dms", d.Milliseconds())
}

// failureText turns the six frozen error classes into one human
// sentence for the page. The original error text is kept out of the
// UI (it stays in the log via the aggregation layer).
func failureText(f *library.Failure) string {
	if f == nil {
		return ""
	}
	switch f.Class {
	case library.ClassTimeout:
		return "这个源响应超时，换个源试试"
	case library.ClassNetwork:
		return "连不上这个源，检查网络或换个源"
	case library.ClassParse:
		return "这个源返回的内容看不懂，可能已失效"
	case library.ClassUnsupported:
		return "这个源的类型暂时不支持"
	case library.ClassAuth:
		return "这个源需要先登录"
	case library.ClassPlatform:
		return "这个源在这个系统上用不了"
	default:
		return "这个源没返回结果"
	}
}

// searchEmptyText is the whole-search failure line (no config yet,
// store gone, ...). store.ErrNotFound from SearchAll means no
// current config — the import-guide state.
func searchEmptyText(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, store.ErrNotFound) {
		return "还没导入配置，去「设置」里导入后就能搜了"
	}
	return fmt.Sprintf("搜索没跑起来：%v", err)
}

// hotErrorText is the 实时热门 failure line when there is no cached
// feed to fall back on.
func hotErrorText(err error) string {
	if err == nil {
		return ""
	}
	return "热门列表没拉到，检查网络后重试"
}

// --- 片库 ---

// favCard is one 我的追剧 strip cell: portrait poster, title, the
// service-computed progress line, and a 有新集 badge when the
// favorite has unwatched new episodes. The identity fields reopen
// the saved site on tap (empty for entry-less favorites).
type favCard struct {
	Title    string
	Pic      string
	Progress string
	Badge    string // "有新集" or ""

	ConfigID int64
	SiteKey  string
	EntryKey string
	VideoID  string
}

func favCards(favorites []app.FavoriteView) []favCard {
	cards := make([]favCard, 0, len(favorites))
	for _, f := range favorites {
		badge := ""
		if f.HasNew {
			badge = "有新集"
		}
		cards = append(cards, favCard{
			Title: f.Name, Pic: f.Pic, Progress: f.Progress, Badge: badge,
			ConfigID: f.ConfigID, SiteKey: f.SiteKey, EntryKey: f.EntryKey, VideoID: f.VideoID,
		})
	}
	return cards
}

var chartTabs = [...]struct {
	label string
	kind  douban.Kind
}{
	{"电影", douban.Movie},
	{"电视", douban.TV},
	{"综艺", douban.Show},
	{"动画", douban.Animation},
	{"纪录片", douban.Documentary},
}

// chartErrorText is the 豆瓣榜单 failure line (no cached feed).
func chartErrorText(err error) string {
	if err == nil {
		return ""
	}
	return "榜单没拉到，检查网络后重试"
}

// --- 直播 ---

// liveChannelRow is one channel line in a group. Streams carries
// the playable addresses for the player page.
type liveChannelRow struct {
	Name       string
	Logo       string
	SourceName string
	SourceID   int64
	Group      string
	Favorite   bool
	Streams    []iptv.Stream
}

type liveGroupVM struct {
	Name     string
	Channels []liveChannelRow
}

func liveGroupsOf(result app.LiveResult) []liveGroupVM {
	groups := make([]liveGroupVM, 0, len(result.Groups))
	for _, g := range result.Groups {
		vm := liveGroupVM{Name: g.Name}
		for _, ch := range g.Channels {
			vm.Channels = append(vm.Channels, liveChannelRow{
				Name:       ch.Channel.Name,
				Logo:       ch.Channel.Logo,
				SourceName: ch.SourceName,
				SourceID:   ch.SourceID,
				Group:      g.Name,
				Favorite:   ch.Favorite,
				Streams:    ch.Channel.Streams,
			})
		}
		groups = append(groups, vm)
	}
	return groups
}

// liveFailureText is the per-source failure line on the live page.
func liveFailureText(name string) string {
	if strings.TrimSpace(name) == "" {
		name = "直播源"
	}
	return fmt.Sprintf("「%s」没拉到，检查网络后重试", name)
}

// liveChannelCount totals the channels across groups (empty-state
// decisions in the view).
func liveChannelCount(groups []liveGroupVM) int {
	n := 0
	for _, g := range groups {
		n += len(g.Channels)
	}
	return n
}

// --- 设置 ---

// configRow is one 源管理 line: name, current mark, last failure.
type configRow struct {
	ID        int64
	Name      string
	IsCurrent bool
	LastError string
}

func configRowsOf(configs []store.Config) []configRow {
	rows := make([]configRow, 0, len(configs))
	for _, cfg := range configs {
		name := strings.TrimSpace(cfg.Name)
		if name == "" {
			name = "未命名配置"
		}
		rows = append(rows, configRow{ID: cfg.ID, Name: name, IsCurrent: cfg.IsCurrent, LastError: cfg.LastError})
	}
	return rows
}

// importErrorText is the config-import failure line. The importer's
// own user-facing wording （这个地址里没有影视站点…） passes through
// verbatim; anything else gets a plain prefix.
func importErrorText(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if strings.Contains(msg, "没有影视站点") || strings.Contains(msg, "没有直播频道") {
		return msg
	}
	return fmt.Sprintf("导入没成功：%v", err)
}

// panRow is one 网盘账号 line.
type panRow struct {
	Label      string
	StatusText string // 已登录 / 未登录
	ActionText string // 退出 / 登录
	LoggedIn   bool
}

func panRowsOf(states []app.PanProviderState) []panRow {
	rows := make([]panRow, 0, len(states))
	for _, st := range states {
		status, action := "未登录", "登录"
		if st.LoggedIn {
			status, action = "已登录", "退出"
		}
		rows = append(rows, panRow{Label: st.Label, StatusText: status, ActionText: action, LoggedIn: st.LoggedIn})
	}
	return rows
}

// Quality preference values follow pan.Credentials.PreferredQuality
// (auto, 4k, 2k, 1080p, original); "" is auto, matching
// playback.New's empty-means-auto contract.
var (
	qualityLabels = []string{"自动", "4K", "2K", "1080p", "原画"}
	qualityValues = []string{"", "4k", "2k", "1080p", "original"}
)

func qualityIndex(value string) int {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "auto" {
		v = ""
	}
	for i, qv := range qualityValues {
		if qv == v {
			return i
		}
	}
	return 0
}

// Danmaku display defaults mirror the desktop's
// defaultDanmakuPreferences (cmd/xiaomu/danmaku.go).
const (
	danmakuDefaultSize    = 22.0
	danmakuDefaultOpacity = 0.85
)

// danmakuDensityLabels/Values: the desktop stores density as
// ""/low/high; labels are the plain-language rendering.
var (
	danmakuDensityLabels = []string{"适中", "稀疏", "密集"}
	danmakuDensityValues = []string{"", "low", "high"}
)

func danmakuDensityIndex(value string) int {
	for i, v := range danmakuDensityValues {
		if v == value {
			return i
		}
	}
	return 0
}

// densityPctFromValue / densityValueFromPct map between the stored
// three-step density and the settings sheet's 0–100 slider
// (prototype sh-settings). The stored values stay ""/low/high.
func densityPctFromValue(value string) float64 {
	switch value {
	case "low":
		return 20
	case "high":
		return 80
	default:
		return 50
	}
}

func densityValueFromPct(pct float64) string {
	switch {
	case pct < 35:
		return "low"
	case pct > 65:
		return "high"
	default:
		return ""
	}
}

// searchStatusText is the search page's right-side status line
// (prototype #srcStatus): while streaming, how many sources have
// answered; once done, the total and the timeout count. total<=0
// means the source count is unknown (no config read yet).
func searchStatusText(total, arrived, timeouts int, done bool) string {
	if done {
		if timeouts > 0 {
			return fmt.Sprintf("%d 个源搜完 · %d 个超时", arrived, timeouts)
		}
		return fmt.Sprintf("%d 个源搜完", arrived)
	}
	if total > 0 {
		return fmt.Sprintf("正在搜 %d 个源 · 已返回 %d", total, arrived)
	}
	return fmt.Sprintf("正在搜各源 · 已返回 %d", arrived)
}

// --- 详情页 ---

// detailMetaLine is the detail page's meta line ("2023 · 电视剧 ·
// 30 集"), skipping whatever the source did not provide.
func detailMetaLine(d catalog.Detail) string {
	parts := []string{}
	if y := strings.TrimSpace(d.Year); y != "" {
		parts = append(parts, y)
	}
	if t := strings.TrimSpace(d.Type); t != "" {
		parts = append(parts, t)
	}
	if n := episodeTotal(d); n > 0 {
		parts = append(parts, fmt.Sprintf("%d 集", n))
	}
	return strings.Join(parts, " · ")
}

// episodeTotal counts episodes on the longest line (sources list
// the same title, so the max is the fullest count).
func episodeTotal(d catalog.Detail) int {
	n := 0
	for _, src := range d.Sources {
		if len(src.Episodes) > n {
			n = len(src.Episodes)
		}
	}
	return n
}

// lineIndexByName finds a line （线路） by name; -1 when absent.
func lineIndexByName(d catalog.Detail, name string) int {
	for i, src := range d.Sources {
		if src.Name == name {
			return i
		}
	}
	return -1
}

// episodeIndexByName finds an episode by exact name, then by equal
// episode number ("第3集" vs "03" vs "EP3" — the desktop's
// same-name/same-number rule for source switching); -1 when absent.
func episodeIndexByName(eps []catalog.Episode, name string) int {
	name = strings.TrimSpace(name)
	if name == "" {
		return -1
	}
	for i, ep := range eps {
		if strings.TrimSpace(ep.Name) == name {
			return i
		}
	}
	want := episodeNumberOf(name)
	if want <= 0 {
		return -1
	}
	for i, ep := range eps {
		if episodeNumberOf(ep.Name) == want {
			return i
		}
	}
	return -1
}

// episodeNumberOf extracts the first number in an episode name
// ("第03集" → 3, "EP12" → 12); 0 when there is none.
func episodeNumberOf(name string) int {
	n := 0
	seen := false
	for _, r := range name {
		if r >= '0' && r <= '9' {
			n = n*10 + int(r-'0')
			seen = true
			continue
		}
		if seen {
			break
		}
	}
	return n
}

// resumeSelection picks the line/episode a detail page opens on:
// the saved history line+episode when they still exist, else the
// first line's first episode.
func resumeSelection(d catalog.Detail, h store.History, hasHistory bool) (lineIdx, epIdx int) {
	if len(d.Sources) == 0 {
		return 0, 0
	}
	if hasHistory {
		if li := lineIndexByName(d, h.Line); li >= 0 {
			if ei := episodeIndexByName(d.Sources[li].Episodes, h.Episode); ei >= 0 {
				return li, ei
			}
			return li, 0
		}
		for li, src := range d.Sources {
			if ei := episodeIndexByName(src.Episodes, h.Episode); ei >= 0 {
				return li, ei
			}
		}
	}
	return 0, 0
}

// playButtonLabel is the detail page's main button. Resume always
// names the episode (继续播放 第N集). Anything else is 播放第N集 when
// the name has a number, 播放 when there is no episode, and 播放 plus
// the name for a title that is not an episode number.
func playButtonLabel(episodeName string, episodeIndex int, isResume bool) string {
	n := episodeNumberOf(episodeName)
	if isResume {
		if n <= 0 {
			if episodeIndex < 0 {
				episodeIndex = 0
			}
			n = episodeIndex + 1
		}
		return fmt.Sprintf("继续播放 第%d集", n)
	}
	name := strings.TrimSpace(episodeName)
	if name == "" {
		return "播放"
	}
	if n > 0 && (isAllDigits(name) || strings.Contains(name, "集") || strings.HasPrefix(strings.ToUpper(name), "EP")) {
		return fmt.Sprintf("播放第%d集", n)
	}
	return "播放" + name
}

// episodeChipLabel is the square's text: a bare number when the name
// is just 第N集, otherwise the name itself (正片, 花絮).
func episodeChipLabel(name string) string {
	name = strings.TrimSpace(name)
	if n := episodeNumberOf(name); n > 0 {
		digits := ""
		for _, r := range name {
			if r >= '0' && r <= '9' {
				digits += string(r)
				continue
			}
			if digits != "" {
				break
			}
		}
		rest := strings.Trim(name, "第集集 ")
		if digits != "" && (rest == digits || strings.Trim(rest, "集") == digits) {
			return digits
		}
		trimmed := strings.TrimPrefix(name, "第")
		trimmed = strings.TrimSuffix(trimmed, "集")
		if trimmed != name && trimmed != "" && !strings.ContainsAny(trimmed, "（(·") {
			return strings.TrimSpace(trimmed)
		}
	}
	return name
}

// packChipRows packs labels into rows of at most limit characters,
// counting each pill as its text length. A label longer than limit
// sits on a row of its own.
func packChipRows(labels []string, limit int) [][]int {
	if limit < 1 {
		limit = 1
	}
	var rows [][]int
	var row []int
	used := 0
	for i, label := range labels {
		n := len([]rune(strings.TrimSpace(label)))
		if n < 1 {
			n = 1
		}
		if len(row) > 0 && used+n > limit {
			rows = append(rows, row)
			row = nil
			used = 0
		}
		row = append(row, i)
		used += n
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return rows
}

// qualityBadgeText is the display-only resolution mark. Empty when
// the frame size is not known yet.
func qualityBadgeText(width, height int) string {
	short := width
	if height > 0 && (height < short || short <= 0) {
		short = height
	}
	switch {
	case short >= 2160:
		return "4K"
	case short >= 1440:
		return "2K"
	case short >= 1080:
		return "1080P"
	case short >= 720:
		return "720P"
	case short >= 480:
		return "480P"
	case short > 0:
		return fmt.Sprintf("%dP", short)
	default:
		return ""
	}
}

// nextPlaybackRate cycles 1 → 1.25 → 1.5 → 2 → 0.5 → 0.75.
func nextPlaybackRate(rate float64) float64 {
	cycle := []float64{1, 1.25, 1.5, 2, 0.5, 0.75}
	for i, item := range cycle {
		if math.Abs(item-rate) < 0.01 {
			return cycle[(i+1)%len(cycle)]
		}
	}
	return cycle[0]
}

func rateButtonLabel(rate float64) string {
	return fmt.Sprintf("%.1fx", rate)
}

func formatClockPair(cur, dur time.Duration) string {
	return formatClock(cur) + "/" + formatClock(dur)
}

// detailErrorText is the detail page's load failure line.
func detailErrorText(err error) string {
	if err == nil {
		return ""
	}
	var failure *library.Failure
	if errors.As(err, &failure) {
		return failureText(failure)
	}
	return "详情没拉到，检查网络后重试"
}

// --- 播放页 ---

// formatClock renders a playback position ("12:34", "1:02:03").
func formatClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	h, m, s := total/3600, (total%3600)/60, total%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%d:%02d", m, s)
}

func rateLabel(rate float64) string {
	if rate == 1 {
		return "1.0×"
	}
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", rate), "0"), ".") + "×"
}

// playerErrorText is the player page's open/play failure line.
// Classified source failures reuse the six-class wording; anything
// else (proxy, player engine) gets the plain network line — the
// raw error stays in the log.
func playerErrorText(err error) string {
	if err == nil {
		return ""
	}
	var failure *library.Failure
	if errors.As(err, &failure) {
		return failureText(failure)
	}
	return "播放失败，检查网络后重试"
}

// danmakuPrefs is the player page's display-settings snapshot,
// read from the danmaku.* settings keys (desktop defaults:
// size 22, opacity 0.85, speed 0.5, area 0.5, merge repeat on).
type danmakuPrefs struct {
	Enabled         bool
	Size            float64
	Opacity         float64
	Speed           float64
	Area            float64
	Density         string // "", "low", "high"
	HideTop         bool
	HideBottom      bool
	HideColor       bool
	MergeRepeat     bool
	ProtectSubtitle bool
	Blocked         string
}

func defaultDanmakuPrefs() danmakuPrefs {
	return danmakuPrefs{Size: danmakuDefaultSize, Opacity: danmakuDefaultOpacity, Speed: 0.5, Area: 0.5, MergeRepeat: true}
}

// normalized clamps the prefs to the desktop's accepted ranges
// (cmd/xiaomu danmakuPreferences.normalized).
func (p danmakuPrefs) normalized() danmakuPrefs {
	if p.Size < 14 || p.Size > 36 {
		p.Size = danmakuDefaultSize
	}
	if p.Opacity < 0.1 || p.Opacity > 1 {
		p.Opacity = danmakuDefaultOpacity
	}
	if p.Speed < 0.25 || p.Speed > 1.5 {
		p.Speed = 0.5
	}
	if p.Area < 0.25 || p.Area > 1 {
		p.Area = 0.5
	}
	switch p.Density {
	case "", "low", "high":
	default:
		p.Density = ""
	}
	p.Blocked = strings.TrimSpace(p.Blocked)
	return p
}

// filterDanmaku applies the display filters (blocked words, hidden
// modes/colors, repeat merging) through the ported danmaku.Filter.
func filterDanmaku(comments []danmaku.Comment, p danmakuPrefs) []danmaku.Comment {
	return danmaku.Filter(comments, danmaku.FilterOptions{
		HideTop:     p.HideTop,
		HideBottom:  p.HideBottom,
		HideColor:   p.HideColor,
		MergeRepeat: p.MergeRepeat,
		Blocked:     danmaku.ParseBlockedTerms(p.Blocked),
	})
}

// danmakuDensityParams mirrors the desktop's lane mapping
// (cmd/xiaomu danmakuDensityParams).
func danmakuDensityParams(density string) (maxRows int, minGap float32) {
	switch density {
	case "low":
		return 4, 48
	case "high":
		return 18, 8
	default:
		return 12, 12
	}
}

// danmakuStatusText is the below-player status line for the
// automatic match outcome （桌面状态：已加载/待选/无弹幕）.
func danmakuStatusText(status app.DanmakuStatus, count int, err error) string {
	if err != nil {
		return "匹配失败，点这里手动搜"
	}
	switch status {
	case app.DanmakuMatched:
		return fmt.Sprintf("已加载 %d 条", count)
	case app.DanmakuCandidates:
		return "没自动对上，点这里手动选"
	case app.DanmakuEmpty:
		return "没找到弹幕，点这里手动搜"
	default:
		return "正在自动匹配…"
	}
}

// clampDanmakuOffset bounds the session offset to the prototype's
// ±10s slider range.
func clampDanmakuOffset(d time.Duration) time.Duration {
	return min(max(d, -10*time.Second), 10*time.Second)
}

func formatDanmakuOffset(d time.Duration) string {
	if d == 0 {
		return "0s"
	}
	return fmt.Sprintf("%+.1fs", d.Seconds())
}
