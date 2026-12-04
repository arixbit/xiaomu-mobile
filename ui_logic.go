// Pure view-model helpers for the home page: card assembly, empty
// states and human failure wording. No ui imports here so the logic
// is unit-testable without a window (ui_home.go renders these).
package main

import (
	"errors"
	"fmt"
	"strings"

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
