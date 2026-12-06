package app

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
)

// Danmaku display settings keys, aligned with the desktop's
// danmakuPreferences JSON field names (cmd/xiaomu/danmaku.go) under
// the danmaku. prefix; danmaku.enabled already existed. Values go
// through Get/SetSetting; rendering stays with the player layer.
const (
	SettingDanmakuAPI             = "danmaku.api"
	SettingDanmakuSize            = "danmaku.size"
	SettingDanmakuOpacity         = "danmaku.opacity"
	SettingDanmakuSpeed           = "danmaku.speed"
	SettingDanmakuArea            = "danmaku.area"
	SettingDanmakuDensity         = "danmaku.density"
	SettingDanmakuHideTop         = "danmaku.hide_top"
	SettingDanmakuHideBottom      = "danmaku.hide_bottom"
	SettingDanmakuHideColor       = "danmaku.hide_color"
	SettingDanmakuMergeRepeat     = "danmaku.merge_repeat"
	SettingDanmakuProtectSubtitle = "danmaku.protect_subtitle"
	SettingDanmakuBlocked         = "danmaku.blocked"
)

// danmakuSource is the slice of danmaku.Client the service layer
// uses; tests substitute a fake or a client pointed at httptest.
type danmakuSource interface {
	Search(ctx context.Context, title, episode string) ([]danmaku.Episode, error)
	Comments(ctx context.Context, id string) ([]danmaku.Comment, error)
}

// DanmakuStatus is the automatic-match outcome the player page
// renders （桌面状态：已加载/待选/无弹幕）.
type DanmakuStatus string

const (
	// DanmakuMatched: one episode matched and its comments loaded.
	DanmakuMatched DanmakuStatus = "matched"
	// DanmakuCandidates: search found episodes but none (or more
	// than one) matched automatically; the user picks.
	DanmakuCandidates DanmakuStatus = "candidates"
	// DanmakuEmpty: the search found nothing.
	DanmakuEmpty DanmakuStatus = "empty"
)

// DanmakuResult is one automatic-match outcome. On DanmakuMatched,
// Episode and Comments are set. Candidates always carries the
// (episode-filtered) search list so the page can offer manual
// selection without re-searching, as the desktop keeps its list.
type DanmakuResult struct {
	Status     DanmakuStatus
	Episode    *danmaku.Episode
	Candidates []danmaku.Episode
	Comments   []danmaku.Comment
}

// DanmakuMatch runs the desktop's automatic flow: search by title
// (and episode number when the episode name carries one), filter
// to that episode, auto-match with the desktop matcher, and load
// the matched episode's comments. When the match succeeds but the
// comment download fails, the result keeps the matched episode and
// candidates with Status DanmakuCandidates alongside the error —
// the desktop keeps its candidate list on failure the same way.
// episode may be a plain number ("3"), a name ("第3集", "EP03",
// a variety date), or "" for a single-episode title.
func (s *Service) DanmakuMatch(ctx context.Context, title, episode string) (DanmakuResult, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return DanmakuResult{}, fmt.Errorf("请输入要查找弹幕的片名")
	}
	episode = strings.TrimSpace(episode)
	client, err := s.danmakuClient()
	if err != nil {
		return DanmakuResult{}, err
	}
	number := danmakuNumber(episode)
	episodeArg := ""
	if number > 0 {
		episodeArg = strconv.Itoa(number)
	}
	episodes, err := client.Search(ctx, title, episodeArg)
	if err != nil {
		return DanmakuResult{}, err
	}
	if number > 0 {
		episodes, _ = filterDanmakuEpisodes(episodes, number)
	}
	if len(episodes) == 0 {
		return DanmakuResult{Status: DanmakuEmpty}, nil
	}
	selected, matched := matchDanmakuEpisodeWithMeta(episodes, title, "", episode, -1, episode == "", "")
	if !matched {
		return DanmakuResult{Status: DanmakuCandidates, Candidates: episodes}, nil
	}
	comments, err := client.Comments(ctx, selected.ID)
	if err != nil {
		return DanmakuResult{Status: DanmakuCandidates, Episode: &selected, Candidates: episodes}, err
	}
	return DanmakuResult{
		Status:     DanmakuMatched,
		Episode:    &selected,
		Candidates: episodes,
		Comments:   comments,
	}, nil
}

// DanmakuSearch looks up the title and narrows numbered results when
// the user supplies an episode. A blank episode lists all candidates.
func (s *Service) DanmakuSearch(ctx context.Context, title, episode string) ([]danmaku.Episode, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, fmt.Errorf("请输入要查找弹幕的片名")
	}
	client, err := s.danmakuClient()
	if err != nil {
		return nil, err
	}
	number := danmakuNumber(episode)
	episodeArg := ""
	if number > 0 {
		episodeArg = strconv.Itoa(number)
	}
	candidates, err := client.Search(ctx, title, episodeArg)
	if err != nil {
		return nil, err
	}
	candidates, _ = filterDanmakuEpisodes(candidates, number)
	return candidates, nil
}

// DanmakuComments loads one candidate episode's comments (the
// desktop's manual selection, loadDanmakuEpisode).
func (s *Service) DanmakuComments(ctx context.Context, id string) ([]danmaku.Comment, error) {
	client, err := s.danmakuClient()
	if err != nil {
		return nil, err
	}
	return client.Comments(ctx, id)
}

// DanmakuLoadSource downloads the danmaku address a site's play
// result carried (playback.Opened.Danmaku). The desktop tries this
// before falling back to search; media cookies and authorization
// headers are not sent to the comment host (danmaku.Load).
func (s *Service) DanmakuLoadSource(ctx context.Context, address string) ([]danmaku.Comment, error) {
	return danmaku.Load(ctx, address)
}

// danmakuClient builds the danmaku client for one call, honoring
// the optional custom service address (danmaku.api setting; empty
// selects the built-in direct provider — the desktop's
// danmakuClient()). Tests inject s.newDanmaku.
func (s *Service) danmakuClient() (danmakuSource, error) {
	if s.newDanmaku != nil {
		return s.newDanmaku()
	}
	address := ""
	if s.store != nil {
		var api string
		if ok, err := s.store.GetSetting(SettingDanmakuAPI, &api); err == nil && ok {
			address = api
		}
	}
	return danmaku.NewClient(address)
}
