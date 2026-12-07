package main

import (
	"errors"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestPlayerIgnoresLateSourceDetail(t *testing.T) {
	p := &playerState{needsSourceDetail: true}
	s := &shell{player: p}
	older := p.beginPlayerRequest()
	latest := p.beginPlayerRequest()
	t.Cleanup(p.cancel)
	detail := catalog.Detail{Name: "当前片源", Sources: []catalog.Source{
		{Name: "线路一", Episodes: []catalog.Episode{{Name: "第1集"}}},
		{Name: "线路二", Episodes: []catalog.Episode{{Name: "第8集"}, {Name: "第9集"}}},
	}}
	if !s.applyPlayerSource(p, latest, detail, nil, "第9集", 120) {
		t.Fatal("the latest source detail should be accepted")
	}
	if s.applyPlayerSource(p, older, catalog.Detail{Name: "旧片源"}, nil, "第1集", 20) {
		t.Fatal("a late result should never start the old source")
	}
	s.applyPlayerSource(p, older, catalog.Detail{}, errors.New("old request failed"), "第1集", 20)
	if older.Err() == nil || p.detail.Name != detail.Name || p.lineIdx != 1 || p.epIdx != 1 || p.startPos != 120 || p.needsSourceDetail || p.openErr != "" {
		t.Fatalf("the latest source and its matching resume point must survive: %+v", p)
	}
	p.needsSourceDetail = true
	retry := p.beginPlayerRequest()
	t.Cleanup(p.cancel)
	if s.applyPlayerSource(p, retry, catalog.Detail{}, errors.New("detail failed"), "第9集", 120) || !p.needsSourceDetail || p.openErr == "" {
		t.Fatal("on failure, retry must still fetch the selected source's detail")
	}
}

func TestDetailFavoriteSavesLatestTap(t *testing.T) {
	const title = "示例影片"
	key := store.NameKey(title)
	write := &detailFavoriteWrite{desired: true, revision: 1}
	d := &detailState{
		detail: catalog.Detail{Name: title}, fav: true, favLoaded: true,
		sources: []detailSource{{videoID: "test", entry: library.Entry{Config: &config.Config{}}}},
	}
	s := &shell{detail: d, favoriteWrites: map[string]*detailFavoriteWrite{key: write}}

	s.toggleDetailFavorite(d)
	if d.fav || write.desired {
		t.Fatal("the second tap should immediately clear the star")
	}
	if !s.finishDetailFavorite(key, write, true, 1, nil) || d.fav || !write.saved {
		t.Fatal("saving the first tap should leave the star clear and queue the second tap")
	}
	if s.finishDetailFavorite(key, write, false, 2, nil) || d.fav || d.favErr != "" || s.favoriteWrites[key] != nil {
		t.Fatal("saving the second tap should settle on unstarred")
	}

	write = &detailFavoriteWrite{desired: true, revision: 1}
	s.favoriteWrites[key] = write
	d.fav = true
	if s.finishDetailFavorite(key, write, true, 1, errors.New("write failed")) || d.fav || d.favErr == "" {
		t.Fatal("a failed final save should restore the last saved state and explain the failure")
	}
}

func TestSearchDistinguishesEmptyResultsAndFailedSources(t *testing.T) {
	s := fakeShell()
	s.search.open, s.search.searching, s.search.searchDone = true, true, true
	s.search.groups = []searchGroup{{Site: "源一"}}
	tt := ui.NewTester(s.view, 320, 700)
	if !tt.HasText("没搜到结果，换个词试试") || tt.HasText("重试搜索") || tt.HasText("只看我的库") || tt.HasText("有弹幕") {
		t.Fatal("a completed empty search should offer the right next step and show only working controls")
	}
	s.search.groups = append(s.search.groups, searchGroup{Site: "源二", Failure: "这个源响应超时", Timeout: true})
	tt.Frame()
	if !tt.HasText("已响应的片源没搜到结果，其余片源搜索失败") || !tt.HasText("重试搜索") || !tt.HasText("2 个源搜完 · 1 个超时") {
		t.Fatal("a timeout should appear as an incomplete search with a retry action")
	}
	s.search.groups[0].Videos = []searchVideo{{Title: "示例影片"}}
	s.search.resultGroupCount = -1
	tt.Frame()
	if !tt.HasText("示例影片") || !tt.HasText("部分片源搜索失败") {
		t.Fatal("a successful result should stay visible when another source times out")
	}
}

func TestMissingResumeSourceOffersTitleSearch(t *testing.T) {
	s := fakeShell()
	s.resumeCard(cwCard{Title: "示例影片"})
	tt := ui.NewTester(s.view, 320, 700)
	if !tt.HasText("这条记录缺少原片源信息") || !tt.HasText("搜索同名影片") || s.home.resumeTitle != "示例影片" {
		t.Fatal("a record without source information should offer a search for that specific title")
	}
	s.search.open = true
	tt.Frame()
	if !tt.HasText("搜索同名影片") {
		t.Fatal("the fallback should also be visible when continuing from the search page")
	}
}
