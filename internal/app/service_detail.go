// Detail-page wiring on the service layer: fetch one title's detail
// from one entry, resolve a stored history/favorite row back to its
// entry, and look up the resume row for a title. The detail and
// player pages (package main) call these; the aggregation layer
// keeps owning budgets, classification and logging.
package app

import (
	"context"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/importer"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// Detail reads one video's detail page from one entry (the detail
// page's load and its source switch). Failures are *library.Failure
// values, classified and logged by the aggregation layer.
func (s *Service) Detail(ctx context.Context, configID int64, entry library.Entry, videoID string) (catalog.Detail, error) {
	detailFn := s.detailFn
	if detailFn == nil {
		detailFn = library.DetailSite
	}
	return detailFn(ctx, configID, s.platform, entry, videoID, "")
}

// EntryByKey resolves a stored entry key (history/favorite rows
// carry it) back to the live entry of its config, so continue
// watching and the follow strip can reopen the exact site. It
// returns store.ErrNotFound when the config or the site is gone
// (deleted config, site removed or disabled by a refresh).
func (s *Service) EntryByKey(configID int64, entryKey string) (library.Entry, error) {
	if s.store == nil {
		return library.Entry{}, ErrNoStore
	}
	entries, err := importer.Entries(s.store, configID)
	if err != nil {
		return library.Entry{}, err
	}
	for _, entry := range entries {
		if entry.Key() == entryKey {
			return entry, nil
		}
	}
	return library.Entry{}, store.ErrNotFound
}

// HistoryFor returns the newest site-kind history row for one
// video on one site — the detail page's resume point and the
// player's continue position. found is false when the title was
// never played from that site.
func (s *Service) HistoryFor(configID int64, siteKey, videoID string) (store.History, bool, error) {
	if s.store == nil {
		return store.History{}, false, nil
	}
	rows, err := s.store.ListHistory(store.HistoryKindSite, 0)
	if err != nil {
		return store.History{}, false, err
	}
	for _, h := range rows { // newest first
		if h.ConfigID == configID && h.SiteKey == siteKey && h.VideoID == videoID {
			return h, true, nil
		}
	}
	return store.History{}, false, nil
}
