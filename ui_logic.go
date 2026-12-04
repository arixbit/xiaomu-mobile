// Pure view-model helpers for the home page: card assembly, empty
// states and human failure wording. No ui imports here so the logic
// is unit-testable without a window (ui_home.go renders these).
package main

import (
	"errors"
	"fmt"
	"strings"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/douban"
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
// text).
type cwCard struct {
	Title    string
	Episode  string // "看到第3集" style, "" when unknown
	Pic      string
	Progress float64
}

func cwCards(history []store.History) []cwCard {
	cards := make([]cwCard, 0, len(history))
	for _, h := range history {
		cards = append(cards, cwCard{
			Title:    h.Name,
			Episode:  episodeLine(h.Episode),
			Pic:      h.Pic,
			Progress: progressFraction(h.Position, h.Duration),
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
	Meta  string // episode count or rating, "" when neither
	Cover string
}

func hotCards(subjects []douban.Subject) []hotCard {
	cards := make([]hotCard, 0, len(subjects))
	for _, s := range subjects {
		cards = append(cards, hotCard{Title: s.Title, Meta: hotMeta(s), Cover: s.Cover})
	}
	return cards
}

// hotMeta prefers the episode count (prototype shows counts only);
// movies without one fall back to the Douban rating.
func hotMeta(s douban.Subject) string {
	if ep := strings.TrimSpace(s.Episodes); ep != "" {
		return ep
	}
	if r := strings.TrimSpace(s.Rating); r != "" {
		return r + " 分"
	}
	return ""
}

// searchGroup is one site's slice of a SearchAll stream: either its
// videos or its normalized failure, rendered under the site's name.
type searchGroup struct {
	Site    string
	Videos  []searchVideo
	Failure string // human wording, "" on success
}

type searchVideo struct {
	Title   string
	Remarks string
	Pic     string
}

func searchGroupOf(r library.SiteResult) searchGroup {
	g := searchGroup{Site: r.Entry.Label()}
	if r.Failure != nil {
		g.Failure = failureText(r.Failure)
		return g
	}
	for _, v := range r.Page.Videos {
		g.Videos = append(g.Videos, searchVideo{Title: v.Name, Remarks: v.Remarks, Pic: v.Pic})
	}
	return g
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
// favorite has unwatched new episodes.
type favCard struct {
	Title    string
	Pic      string
	Progress string
	Badge    string // "有新集" or ""
}

func favCards(favorites []app.FavoriteView) []favCard {
	cards := make([]favCard, 0, len(favorites))
	for _, f := range favorites {
		badge := ""
		if f.HasNew {
			badge = "有新集"
		}
		cards = append(cards, favCard{Title: f.Name, Pic: f.Pic, Progress: f.Progress, Badge: badge})
	}
	return cards
}

// chartKinds are the 豆瓣榜单 tabs in prototype order （电影/电视/综艺）.
var chartKinds = []douban.Kind{douban.Movie, douban.TV, douban.Show}

var chartLabels = []string{"电影", "电视", "综艺"}

// chartErrorText is the 豆瓣榜单 failure line (no cached feed).
func chartErrorText(err error) string {
	if err == nil {
		return ""
	}
	return "榜单没拉到，检查网络后重试"
}

// --- 直播 ---

// liveChannelRow is one channel line in a group.
type liveChannelRow struct {
	Name       string
	Logo       string
	SourceName string
	SourceID   int64
	Group      string
	Favorite   bool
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
