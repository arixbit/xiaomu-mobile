package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
)

// danmakuTestServer fakes a Dandanplay-compatible service with
// made-up titles only (no real platform responses in the repo).
func danmakuTestServer(t *testing.T, searchBody string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/api/v2/search/episodes"):
			io.WriteString(w, searchBody)
		case strings.HasSuffix(r.URL.Path, "/api/v2/comment/103"):
			io.WriteString(w, `{"errorCode":0,"comments":[{"p":"1.5,1,25,16777215","m":"示例弹幕一"},{"p":"3,1,25,16777215","m":"示例弹幕二"}]}`)
		case strings.HasSuffix(r.URL.Path, "/api/v2/comment/201"):
			io.WriteString(w, `{"errorCode":0,"comments":[{"p":"2,1,25,16777215","m":"候选弹幕"}]}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func danmakuTestService(t *testing.T, server *httptest.Server) *Service {
	t.Helper()
	_, s := newTestService(t)
	s.newDanmaku = func() (danmakuSource, error) { return danmaku.NewClient(server.URL) }
	return s
}

const danmakuSearchOneSeries = `{"errorCode":0,"animes":[{"animeId":11,"animeTitle":"示例剧","episodes":[` +
	`{"episodeId":101,"episodeTitle":"第1集"},{"episodeId":102,"episodeTitle":"第2集"},{"episodeId":103,"episodeTitle":"第3集"}]}]}`

func TestDanmakuMatch(t *testing.T) {
	s := danmakuTestService(t, danmakuTestServer(t, danmakuSearchOneSeries))
	result, err := s.DanmakuMatch(context.Background(), "示例剧", "第3集")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != DanmakuMatched {
		t.Fatalf("status = %s, want matched (candidates %v)", result.Status, result.Candidates)
	}
	if result.Episode == nil || result.Episode.ID != "103" {
		t.Fatalf("episode = %+v", result.Episode)
	}
	if len(result.Comments) != 2 || result.Comments[0].Text != "示例弹幕一" {
		t.Fatalf("comments = %+v", result.Comments)
	}
	if len(result.Candidates) != 1 {
		t.Fatalf("candidates = %v, want the filtered episode list", result.Candidates)
	}
}

func TestDanmakuMatchEpisodeForms(t *testing.T) {
	s := danmakuTestService(t, danmakuTestServer(t, danmakuSearchOneSeries))
	for _, episode := range []string{"3", "EP03", "第三集"} {
		result, err := s.DanmakuMatch(context.Background(), "示例剧", episode)
		if err != nil {
			t.Fatalf("episode %q: %v", episode, err)
		}
		if result.Status != DanmakuMatched || result.Episode == nil || result.Episode.ID != "103" {
			t.Fatalf("episode %q: status %s episode %+v", episode, result.Status, result.Episode)
		}
	}
}

func TestDanmakuMatchAmbiguous(t *testing.T) {
	body := `{"errorCode":0,"animes":[` +
		`{"animeId":11,"animeTitle":"示例剧","episodes":[{"episodeId":103,"episodeTitle":"第3集"}]},` +
		`{"animeId":12,"animeTitle":"示例剧","episodes":[{"episodeId":201,"episodeTitle":"第3集"}]}]}`
	s := danmakuTestService(t, danmakuTestServer(t, body))
	result, err := s.DanmakuMatch(context.Background(), "示例剧", "第3集")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != DanmakuCandidates || len(result.Candidates) != 2 {
		t.Fatalf("status %s candidates %v, want 2 candidates", result.Status, result.Candidates)
	}
	if len(result.Comments) != 0 {
		t.Fatalf("comments loaded on ambiguous match: %v", result.Comments)
	}
}

func TestDanmakuMatchEmpty(t *testing.T) {
	s := danmakuTestService(t, danmakuTestServer(t, `{"errorCode":0,"animes":[]}`))
	result, err := s.DanmakuMatch(context.Background(), "示例剧", "第3集")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != DanmakuEmpty {
		t.Fatalf("status = %s, want empty", result.Status)
	}
	if _, err := s.DanmakuMatch(context.Background(), " ", ""); err == nil {
		t.Fatal("empty title accepted")
	}
}

func TestDanmakuSearchAndComments(t *testing.T) {
	s := danmakuTestService(t, danmakuTestServer(t, danmakuSearchOneSeries))
	candidates, err := s.DanmakuSearch(context.Background(), "示例剧", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(candidates) != 3 {
		t.Fatalf("candidates = %v, want 3", candidates)
	}
	comments, err := s.DanmakuComments(context.Background(), candidates[2].ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 2 {
		t.Fatalf("comments = %v", comments)
	}
	if _, err := s.DanmakuSearch(context.Background(), "", "3"); err == nil {
		t.Fatal("empty keyword accepted")
	}
}

func TestDanmakuSearchKeepsTitleAndEpisodeSeparate(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("anime") != "示例剧" || q.Get("episode") != "3" {
			t.Errorf("search query = %v, want the title and episode as separate arguments", q)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		io.WriteString(w, danmakuSearchOneSeries)
	}))
	defer server.Close()
	s := danmakuTestService(t, server)
	candidates, err := s.DanmakuSearch(context.Background(), " 示例剧 ", "第3集")
	if err != nil || len(candidates) != 1 || candidates[0].ID != "103" {
		t.Fatalf("candidates = %v, error = %v, want episode 103 alone", candidates, err)
	}
}

func TestDanmakuLoadSource(t *testing.T) {
	_, s := newTestService(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<i><d p="1,1,25,16777215">片源弹幕</d></i>`)
	}))
	defer server.Close()
	comments, err := s.DanmakuLoadSource(context.Background(), server.URL+"/danmaku.xml")
	if err != nil {
		t.Fatal(err)
	}
	if len(comments) != 1 || comments[0].Text != "片源弹幕" {
		t.Fatalf("comments = %+v", comments)
	}
	if _, err := s.DanmakuLoadSource(context.Background(), "ftp://example.com/x"); err == nil {
		t.Fatal("invalid source address accepted")
	}
}

func TestDanmakuMatcherUnits(t *testing.T) {
	numbers := map[string]int{
		"第3集":        3,
		"第三集":        3,
		"EP03":       3,
		"01 标题":      1,
		"正片":         0,
		"2026-10-10": 0,
	}
	for name, want := range numbers {
		if got := danmakuNumber(name); got != want {
			t.Errorf("danmakuNumber(%q) = %d, want %d", name, got, want)
		}
	}
	if got := danmakuDateKey("2026-10-10期"); got != "20261010" {
		t.Errorf("danmakuDateKey = %q", got)
	}
	// Unnumbered variety installments fall back to the full list.
	episodes := []danmaku.Episode{
		{ID: "1", Anime: "示例综艺", Name: "2026-10-10"},
		{ID: "2", Anime: "示例综艺", Name: "2026-10-17"},
	}
	filtered, fellBack := filterDanmakuEpisodes(episodes, 3)
	if !fellBack || len(filtered) != 2 {
		t.Errorf("variety fallback = %v, %v", filtered, fellBack)
	}
	filtered, fellBack = filterDanmakuEpisodes(episodes, 0)
	if fellBack || len(filtered) != 2 {
		t.Errorf("no-number filter = %v, %v", filtered, fellBack)
	}
}
