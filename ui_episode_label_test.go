package main

import (
	"testing"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/egoist/mygo/ui"
)

func TestEpisodeMarqueeScrollsOverflowBetweenBothEnds(t *testing.T) {
	overflow := float32(180)
	start := time.Unix(0, 0)
	travel := time.Duration(float64(overflow) / episodeMarqueeSpeed * float64(time.Second))
	for _, tc := range []struct {
		at   time.Duration
		want float32
	}{
		{0, 0},
		{episodeMarqueeHold - time.Millisecond, 0},
		{episodeMarqueeHold + travel/2, overflow / 2},
		{episodeMarqueeHold + travel, overflow},
		{2*episodeMarqueeHold + travel - time.Millisecond, overflow},
		{2*episodeMarqueeHold + travel + travel/4, overflow * 3 / 4},
	} {
		if got := episodeMarqueeOffset(start.Add(tc.at), overflow, 0); got != tc.want {
			t.Fatalf("offset at %v = %v, want %v", tc.at, got, tc.want)
		}
	}
	if got := episodeMarqueeOffset(start, 0, 3); got != 0 {
		t.Fatalf("label that fits should not move: %v", got)
	}
}

func TestLongDatedEpisodeStaysReadableAndAnimates(t *testing.T) {
	s := fakeShell()
	const episode = "2026年12月10日 纯享版"
	s.detail = &detailState{
		fromTab: tabHome,
		epsOpen: true,
		detail: catalog.Detail{
			Name: "示例综艺",
			Sources: []catalog.Source{{
				Name: "线路一",
				Episodes: []catalog.Episode{
					{Name: episode},
					{Name: "2026年12月11日 加更"},
				},
			}},
		},
	}
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText(episode) {
		t.Fatal("the full dated episode should stay available to accessibility and the marquee")
	}
	// The marquee offset follows wall-clock phase with a 1.2s hold at each
	// end, and the visible width only changes once the label has scrolled
	// past the viewport edge — so starting the tester at the real time
	// makes a single jump land inside a hold or on the flat part of the
	// travel and show no movement. Pin the clock mid-travel instead:
	// measure the label, start halfway through the forward run, and the
	// label must move after half a second.
	var textWidth float32
	ui.NewTester(func(c *ui.Context) {
		textWidth, _ = c.MeasureText(0, ui.Span{Text: episodeChipLabel(episode), Size: 13})
	}, 100, 40)
	overflow := textWidth - 40
	if overflow <= 0 {
		t.Fatal("the dated episode label should overflow its chip")
	}
	travel := time.Duration(float64(overflow) / episodeMarqueeSpeed * float64(time.Second))
	marquee := ui.NewTesterWith(func(c *ui.Context) {
		episodeLabel(c, episode, ui.RGB(255, 255, 255), false, 40, 0)
	}, 100, 40, ui.TesterOptions{Now: time.Unix(0, 0).Add(episodeMarqueeHold + travel/2)})
	before, ok := marquee.Find(episode)
	if !ok {
		t.Fatal("the marquee should expose its complete label")
	}
	marquee.Advance(500 * time.Millisecond)
	after, _ := marquee.Find(episode)
	if after == before {
		t.Fatalf("an overflowing episode label should scroll: before %+v, after %+v", before, after)
	}
	if !tt.HasText(episode) {
		t.Fatal("the dated episode should remain complete while scrolling")
	}
}
