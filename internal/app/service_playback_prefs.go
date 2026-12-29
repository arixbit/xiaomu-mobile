package app

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// Playback failover & skip settings keys.
const (
	SettingSmartAds          = "playback.smartAds"
	SettingAutoFailover      = "playback.autoFailover"
	SettingStartupTimeoutSec = "playback.startupTimeoutSec"
	SettingSkipIntroOutro    = "playback.skipIntroOutro"

	DefaultStartupTimeoutSec = 15
	MinStartupTimeoutSec     = 5
	MaxStartupTimeoutSec     = 60

	// SourceDemoteThreshold is the number of consecutive playback failures
	// before a source is marked degraded and demoted in search results.
	SourceDemoteThreshold = 2
	// SourceDemoteDecay clears stale failure demotions after 24 hours so a
	// temporarily slow source is not permanently penalized.
	SourceDemoteDecay = 24 * time.Hour
)

// NormalizeStartupTimeoutSec clamps a configured startup timeout into a safe range.
func NormalizeStartupTimeoutSec(sec int) int {
	if sec < MinStartupTimeoutSec || sec > MaxStartupTimeoutSec {
		return DefaultStartupTimeoutSec
	}
	return sec
}

// IsSourceDegraded reports whether a source currently meets the consecutive
// failure demotion threshold within the decay window.
func IsSourceDegraded(h store.SourceHealth, now time.Time) bool {
	if h.ConsecutiveFailures < SourceDemoteThreshold {
		return false
	}
	if h.LastFailureAt > 0 && now.Unix()-h.LastFailureAt > int64(SourceDemoteDecay.Seconds()) {
		return false
	}
	return true
}

type sourceMemoryRecord struct {
	Success   int   `json:"success"`
	Fail      int   `json:"fail"`
	UpdatedAt int64 `json:"updated_at"`
}

func decodeSourceMemoryRecords(raw string) map[string]sourceMemoryRecord {
	out := map[string]sourceMemoryRecord{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// RecordSourcePlaybackSuccess resets the source's consecutive failure counter
// and remembers this source/line as the preferred working choice for title.
func (s *Service) RecordSourcePlaybackSuccess(title, entryKey, line string) error {
	if s.store == nil {
		return ErrNoStore
	}
	entryKey = strings.TrimSpace(entryKey)
	if entryKey == "" {
		return nil
	}
	if err := s.store.RecordSourceSuccess(entryKey); err != nil {
		return err
	}
	nameKey := store.NameKey(title)
	if nameKey == "" {
		return nil
	}
	mem, _, err := s.store.GetSourceMemory(nameKey)
	if err != nil {
		return err
	}
	recs := decodeSourceMemoryRecords(mem.RecordsJSON)
	r := recs[entryKey]
	r.Success++
	r.UpdatedAt = time.Now().Unix()
	recs[entryKey] = r
	raw, _ := json.Marshal(recs)
	return s.store.PutSourceMemory(store.SourceMemory{
		NameKey:           nameKey,
		PreferredEntryKey: entryKey,
		PreferredLine:     strings.TrimSpace(line),
		RecordsJSON:       string(raw),
	})
}

// RecordSourcePlaybackFailure increments consecutive failure counts for entryKey
// and updates per-title failure history. If the previously preferred source for
// title reaches the demotion threshold, its preferred mark is cleared.
func (s *Service) RecordSourcePlaybackFailure(title, entryKey string) error {
	if s.store == nil {
		return ErrNoStore
	}
	entryKey = strings.TrimSpace(entryKey)
	if entryKey == "" {
		return nil
	}
	if err := s.store.RecordSourceFailure(entryKey); err != nil {
		return err
	}
	nameKey := store.NameKey(title)
	if nameKey == "" {
		return nil
	}
	mem, found, err := s.store.GetSourceMemory(nameKey)
	if err != nil {
		return err
	}
	recs := decodeSourceMemoryRecords(mem.RecordsJSON)
	r := recs[entryKey]
	r.Fail++
	r.UpdatedAt = time.Now().Unix()
	recs[entryKey] = r
	raw, _ := json.Marshal(recs)
	prefEntry := mem.PreferredEntryKey
	prefLine := mem.PreferredLine
	if found && prefEntry == entryKey {
		if h, ok, _ := s.store.GetSourceHealth(entryKey); ok && h.ConsecutiveFailures >= SourceDemoteThreshold {
			prefEntry = ""
			prefLine = ""
		}
	}
	return s.store.PutSourceMemory(store.SourceMemory{
		NameKey:           nameKey,
		PreferredEntryKey: prefEntry,
		PreferredLine:     prefLine,
		RecordsJSON:       string(raw),
	})
}

// RevertSourcePlaybackFailure undoes one failure count when a user reverts an
// automatic failover.
func (s *Service) RevertSourcePlaybackFailure(entryKey string) error {
	if s.store == nil {
		return ErrNoStore
	}
	return s.store.RevertSourceFailure(entryKey)
}

// SourceHealthMap returns all tracked source health entries keyed by entry key.
func (s *Service) SourceHealthMap() map[string]store.SourceHealth {
	if s.store == nil {
		return nil
	}
	m, err := s.store.ListSourceHealth()
	if err != nil {
		return nil
	}
	return m
}

// SourceMemoryMap returns remembered per-title preferred sources keyed by NameKey.
func (s *Service) SourceMemoryMap() map[string]store.SourceMemory {
	if s.store == nil {
		return nil
	}
	m, err := s.store.ListSourceMemories()
	if err != nil {
		return nil
	}
	return m
}

// PreferredSource returns the remembered working source and line for a title.
func (s *Service) PreferredSource(title string) (entryKey, line string, ok bool) {
	if s.store == nil {
		return "", "", false
	}
	key := store.NameKey(title)
	if key == "" {
		return "", "", false
	}
	mem, found, err := s.store.GetSourceMemory(key)
	if err != nil || !found || mem.PreferredEntryKey == "" {
		return "", "", false
	}
	return mem.PreferredEntryKey, mem.PreferredLine, true
}

// RecordSourceLatency persists one measured response latency for a source.
func (s *Service) RecordSourceLatency(entryKey string, d time.Duration) {
	if s.store == nil || d <= 0 {
		return
	}
	entryKey = strings.TrimSpace(entryKey)
	if entryKey == "" {
		return
	}
	_ = s.store.RecordLatency(entryKey, d.Milliseconds(), time.Now().Unix())
}

// SourceLatencyMap returns stored latencies keyed by entry key.
func (s *Service) SourceLatencyMap() map[string]time.Duration {
	if s.store == nil {
		return nil
	}
	raw, err := s.store.ListLatencies()
	if err != nil {
		return nil
	}
	out := make(map[string]time.Duration, len(raw))
	for k, ms := range raw {
		if ms > 0 {
			out[k] = time.Duration(ms) * time.Millisecond
		}
	}
	return out
}

// --- 片头片尾跳过 ---

// SiteSkipScopeKey scopes intro/outro markers to a normalized title + source entry
// so different sources with different episode cuts do not collide.
func SiteSkipScopeKey(title, entryKey string) string {
	nk := store.NameKey(title)
	if nk == "" {
		return ""
	}
	return "site:" + nk + "\x00" + strings.TrimSpace(entryKey)
}

// MediaSkipScopeKey scopes intro/outro markers to a media server series/title.
func MediaSkipScopeKey(title, serverStorageID, seriesID string) string {
	nk := store.NameKey(title)
	if nk == "" {
		return ""
	}
	return "media:" + nk + "\x00" + strings.TrimSpace(serverStorageID) + ":" + strings.TrimSpace(seriesID)
}

// GetSkipMarker reads the saved intro/outro marker for scopeKey.
func (s *Service) GetSkipMarker(scopeKey string) (store.SkipMarker, bool, error) {
	if s.store == nil || strings.TrimSpace(scopeKey) == "" {
		return store.SkipMarker{}, false, nil
	}
	return s.store.GetSkipMarker(scopeKey)
}

// SaveSkipMarker saves or updates an intro/outro marker.
func (s *Service) SaveSkipMarker(m store.SkipMarker) error {
	if s.store == nil {
		return ErrNoStore
	}
	return s.store.PutSkipMarker(m)
}

// DeleteSkipMarker clears the saved intro/outro marker for scopeKey.
func (s *Service) DeleteSkipMarker(scopeKey string) error {
	if s.store == nil {
		return ErrNoStore
	}
	return s.store.DeleteSkipMarker(scopeKey)
}

// SmartAdsEnabled defaults to on when there is no saved preference.
func (s *Service) SmartAdsEnabled() bool {
	enabled := true
	if s != nil {
		_, _ = s.GetSetting(SettingSmartAds, &enabled)
	}
	return enabled
}
