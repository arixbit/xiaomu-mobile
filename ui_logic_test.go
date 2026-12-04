package main

import (
	"errors"
	"testing"

	"github.com/arixbit/xiaomu-mobile/internal/douban"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func TestProgressFraction(t *testing.T) {
	cases := []struct {
		pos, dur, want float64
	}{
		{0, 0, 0}, {10, 0, 0}, {0, 100, 0}, {50, 100, 0.5},
		{100, 100, 1}, {120, 100, 1}, {-5, 100, 0},
	}
	for _, tc := range cases {
		if got := progressFraction(tc.pos, tc.dur); got != tc.want {
			t.Errorf("progressFraction(%v,%v) = %v, want %v", tc.pos, tc.dur, got, tc.want)
		}
	}
}

func TestEpisodeLine(t *testing.T) {
	cases := map[string]string{
		"":        "",
		"  ":      "",
		"3":       "看到第3集",
		"03":      "看到第3集",
		"第3集":     "看到第3集",
		"EP3":     "看到EP3",
		"  第12集 ": "看到第12集",
	}
	for in, want := range cases {
		if got := episodeLine(in); got != want {
			t.Errorf("episodeLine(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCwCardsAndEmptySection(t *testing.T) {
	if showContinueSection(cwCards(nil)) {
		t.Error("empty history must hide the section")
	}
	cards := cwCards([]store.History{
		{Name: "甲剧", Episode: "3", Pic: "https://example.com/a.jpg", Position: 30, Duration: 60},
		{Name: "乙片", Position: 0, Duration: 0},
	})
	if !showContinueSection(cards) || len(cards) != 2 {
		t.Fatalf("cards = %+v", cards)
	}
	if cards[0].Episode != "看到第3集" || cards[0].Progress != 0.5 {
		t.Errorf("card0 = %+v", cards[0])
	}
	if cards[1].Episode != "" || cards[1].Progress != 0 {
		t.Errorf("card1 = %+v", cards[1])
	}
}

func TestHotCardsMeta(t *testing.T) {
	cards := hotCards([]douban.Subject{
		{Title: "剧", Episodes: "更新至第5集", Rating: "8.1"},
		{Title: "片", Rating: "7.5"},
		{Title: "无"},
	})
	if cards[0].Meta != "更新至第5集" || cards[1].Meta != "7.5 分" || cards[2].Meta != "" {
		t.Errorf("metas = %q %q %q", cards[0].Meta, cards[1].Meta, cards[2].Meta)
	}
}

func TestFailureText(t *testing.T) {
	for _, class := range []library.Class{
		library.ClassTimeout, library.ClassNetwork, library.ClassParse,
		library.ClassUnsupported, library.ClassAuth, library.ClassPlatform,
		library.ClassNone,
	} {
		if got := failureText(&library.Failure{Class: class, Err: errors.New("boom")}); got == "" {
			t.Errorf("class %q: empty text", class)
		}
	}
	if got := failureText(nil); got != "" {
		t.Errorf("nil failure = %q", got)
	}
}

func TestSearchEmptyText(t *testing.T) {
	if got := searchEmptyText(nil); got != "" {
		t.Errorf("nil err = %q", got)
	}
	if got := searchEmptyText(store.ErrNotFound); got == "" {
		t.Error("ErrNotFound must give the import-guide line")
	}
	if got := searchEmptyText(errors.New("x")); got == "" {
		t.Error("generic err must give a line")
	}
}
