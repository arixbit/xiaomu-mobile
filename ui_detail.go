// The detail page: poster, full-width play button, two-line synopsis
// with the favorite star, episodes, then sources. The same episode
// and source sections are reused under the portrait player. Opened
// from search, continue watching, favorites and chart posters.
package main

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// detailSource is one site's offer of the title being viewed.
type detailSource struct {
	configID int64
	entry    library.Entry
	videoID  string
	label    string
	latency  time.Duration
	fastest  bool
}

type detailState struct {
	sources []detailSource
	srcIdx  int
	fromTab int

	loading bool
	err     string
	detail  catalog.Detail
	hint    string // title hint before the detail loads

	lineIdx  int
	epIdx    int
	epsOpen  bool
	srcOpen  bool
	lineOpen bool
	synOpen  bool

	epRevealed int

	fav       bool
	resume    store.History
	hasResume bool

	epScroll ui.ScrollState
	cancel   context.CancelFunc
}

// openDetail opens the detail page on sources[idx] (the tapped
// source), keeping every source for in-page switching.
func (s *shell) openDetail(sources []detailSource, idx int, hint string) {
	if len(sources) == 0 || idx < 0 || idx >= len(sources) {
		return
	}
	d := &detailState{sources: sources, srcIdx: idx, fromTab: s.tab, hint: hint}
	s.detail = d
	s.loadDetail(d, "")
}

// loadDetail (re)loads the detail for the selected source.
// keepEpisode names the episode to keep selected across a source
// switch ("" = resume point / first episode).
func (s *shell) loadDetail(d *detailState, keepEpisode string) {
	if d.cancel != nil {
		d.cancel()
	}
	src := d.sources[d.srcIdx]
	d.loading = true
	d.err = ""
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	go func() {
		detail, err := s.svc.Detail(ctx, src.configID, src.entry, src.videoID)
		var resume store.History
		var hasResume bool
		if err == nil {
			resume, hasResume, _ = s.svc.HistoryFor(src.configID, src.entry.Site.Key, src.videoID)
		}
		s.update(func() {
			if s.detail != d {
				return
			}
			d.loading = false
			if err != nil {
				if ctx.Err() == nil {
					d.err = detailErrorText(err)
				}
				return
			}
			d.detail = detail
			d.resume, d.hasResume = resume, hasResume
			d.lineIdx, d.epIdx = resumeSelection(detail, resume, hasResume)
			if keepEpisode != "" {
				if ei := episodeIndexByName(d.currentEpisodes(), keepEpisode); ei >= 0 {
					d.epIdx = ei
				}
			}
			d.scrollToCurrentEpisode()
			s.loadDetailFavorite(d)
		})
	}()
}

func (s *shell) loadDetailFavorite(d *detailState) {
	name := d.detail.Name
	if name == "" {
		return
	}
	go func() {
		fav, _ := s.svc.IsFavorite(name)
		s.update(func() {
			if s.detail == d {
				d.fav = fav
			}
		})
	}()
}

func (d *detailState) currentEpisodes() []catalog.Episode {
	if d.lineIdx < 0 || d.lineIdx >= len(d.detail.Sources) {
		return nil
	}
	return d.detail.Sources[d.lineIdx].Episodes
}

func (d *detailState) currentEpisode() (catalog.Episode, bool) {
	eps := d.currentEpisodes()
	if d.epIdx < 0 || d.epIdx >= len(eps) {
		return catalog.Episode{}, false
	}
	return eps[d.epIdx], true
}

// isResumeEpisode reports whether the selection is the saved
// resume point (drives the 继续播放 label and start position).
func (d *detailState) isResumeEpisode() bool {
	if !d.hasResume {
		return false
	}
	ep, ok := d.currentEpisode()
	return ok && episodeIndexByName([]catalog.Episode{ep}, d.resume.Episode) == 0 &&
		(d.resume.Line == "" || d.lineIdx == lineIndexByName(d.detail, d.resume.Line))
}

func (d *detailState) scrollToCurrentEpisode() {
	d.epRevealed = -1
}

func (s *shell) closeDetail() {
	if s.detail != nil && s.detail.cancel != nil {
		s.detail.cancel()
	}
	s.detail = nil
}
