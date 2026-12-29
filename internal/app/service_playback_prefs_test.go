package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func newTestServiceWithStore(t *testing.T) *Service {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return &Service{store: st, platform: "ios"}
}

func TestSourceHealthAndMemoryFlow(t *testing.T) {
	svc := newTestServiceWithStore(t)

	// Record success -> remembers preferred source/line.
	if err := svc.RecordSourcePlaybackSuccess("《示例剧》", "src-a", "线路1"); err != nil {
		t.Fatalf("RecordSourcePlaybackSuccess: %v", err)
	}
	entryKey, line, ok := svc.PreferredSource("示例剧")
	if !ok || entryKey != "src-a" || line != "线路1" {
		t.Fatalf("PreferredSource = (%q, %q, %v), want (src-a, 线路1, true)", entryKey, line, ok)
	}

	// Single failure does not demote or clear preference yet.
	if err := svc.RecordSourcePlaybackFailure("示例剧", "src-a"); err != nil {
		t.Fatalf("RecordSourcePlaybackFailure 1: %v", err)
	}
	hm := svc.SourceHealthMap()
	if IsSourceDegraded(hm["src-a"], time.Now()) {
		t.Fatal("single failure must not demote source")
	}
	if got, _, ok := svc.PreferredSource("示例剧"); !ok || got != "src-a" {
		t.Fatalf("single failure cleared preferred source prematurely: %q %v", got, ok)
	}

	// Second consecutive failure demotes and clears preferred source.
	if err := svc.RecordSourcePlaybackFailure("示例剧", "src-a"); err != nil {
		t.Fatalf("RecordSourcePlaybackFailure 2: %v", err)
	}
	hm = svc.SourceHealthMap()
	if !IsSourceDegraded(hm["src-a"], time.Now()) {
		t.Fatalf("2 consecutive failures should demote source: %+v", hm["src-a"])
	}
	if _, _, ok := svc.PreferredSource("示例剧"); ok {
		t.Fatal("degraded preferred source should be cleared")
	}

	// Reverting one failure lifts demotion.
	if err := svc.RevertSourcePlaybackFailure("src-a"); err != nil {
		t.Fatalf("RevertSourcePlaybackFailure: %v", err)
	}
	hm = svc.SourceHealthMap()
	if IsSourceDegraded(hm["src-a"], time.Now()) {
		t.Fatalf("revert should lift demotion: %+v", hm["src-a"])
	}

	// Decay check: old failures past SourceDemoteDecay are no longer degraded.
	stale := store.SourceHealth{
		EntryKey:            "src-old",
		ConsecutiveFailures: 4,
		LastFailureAt:       time.Now().Add(-SourceDemoteDecay - time.Minute).Unix(),
	}
	if IsSourceDegraded(stale, time.Now()) {
		t.Fatal("stale failures past decay window should not stay degraded")
	}
}

func TestSkipMarkerScopedByTitleAndSource(t *testing.T) {
	svc := newTestServiceWithStore(t)

	k1 := SiteSkipScopeKey("《测试剧》", "src-a")
	k2 := SiteSkipScopeKey("测试剧", "src-b")
	if k1 == "" || k2 == "" || k1 == k2 {
		t.Fatalf("expected distinct scope keys per source: k1=%q k2=%q", k1, k2)
	}
	if err := svc.SaveSkipMarker(store.SkipMarker{
		ScopeKey: k1, NameKey: store.NameKey("测试剧"), EntryKey: "src-a",
		IntroSec: 88, OutroSec: 110, Enabled: true,
	}); err != nil {
		t.Fatalf("SaveSkipMarker: %v", err)
	}
	got, found, err := svc.GetSkipMarker(k1)
	if err != nil || !found || got.IntroSec != 88 || got.OutroSec != 110 || !got.Enabled {
		t.Fatalf("GetSkipMarker(k1) = %+v found=%v err=%v", got, found, err)
	}
	if _, found, err := svc.GetSkipMarker(k2); err != nil || found {
		t.Fatalf("source B must not inherit source A marker: found=%v err=%v", found, err)
	}
	if err := svc.DeleteSkipMarker(k1); err != nil {
		t.Fatalf("DeleteSkipMarker: %v", err)
	}
	if _, found, _ := svc.GetSkipMarker(k1); found {
		t.Fatal("deleted marker should not exist")
	}
}

func TestSmartAdsDefaultAndRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "prefs.db")
	for i := range 2 {
		st, err := store.Open(file)
		if err != nil {
			t.Fatal(err)
		}
		s := &Service{store: st}
		if s.SmartAdsEnabled() != (i == 0) {
			t.Fatal("unexpected setting on launch", i)
		}
		if err := s.SetSetting(SettingSmartAds, false); err != nil {
			t.Fatal(err)
		}
		st.Close()
	}
}
