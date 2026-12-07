// Package importer wires config import to the store: fetch a config
// document, parse its sites, persist them in one transaction
// (docs/schema-v1.md §2.1–2.2). A depot (a urls list of lines) imports
// each line as its own config, matching the multi-config model.
package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// ErrNoSites is returned when an address holds neither film sites nor
// live channels — the same wording the desktop import dialog shows.
var ErrNoSites = errors.New("这个地址里没有影视站点，也没有直播频道")

type Kind int

const (
	All Kind = iota
	VOD
	Live
)

// Options controls one import.
type Options struct {
	Kind Kind
	// Name overrides the display name; empty derives it from the
	// depot line name or the config URL host.
	Name string
	// SetCurrent marks the (first) imported config as current.
	SetCurrent bool
	// Fetch overrides the config fetcher; nil uses config.HTTPFetcher.
	Fetch config.Fetcher
	// Timeout bounds the whole import; zero means 30s.
	Timeout time.Duration
}

// Result is one imported config (or a standalone live import).
type Result struct {
	ConfigID  int64 // 0 for a live-only import with no config row
	Name      string
	URL       string
	SiteCount int
	LiveCount int
}

// Import fetches rawURL and stores every config it resolves to.
// Re-importing a known URL refreshes its site snapshot in place;
// re-importing a deleted config's URL restores it (store semantics).
func Import(ctx context.Context, st *store.Store, rawURL string, opts Options) ([]Result, error) {
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fetch := opts.Fetch
	if fetch == nil {
		fetch = config.HTTPFetcher(nil)
	}
	results, err := importDoc(ctx, st, rawURL, opts.Name, fetch, opts.Kind, 0)
	if err != nil {
		return nil, err
	}
	if opts.SetCurrent {
		for _, result := range results {
			if result.ConfigID != 0 {
				if err := st.SetCurrentConfig(result.ConfigID); err != nil {
					return results, err
				}
				break
			}
		}
	}
	return results, nil
}

func importDoc(ctx context.Context, st *store.Store, rawURL, name string, fetch config.Fetcher, kind Kind, depth int) ([]Result, error) {
	if depth > 4 {
		return nil, fmt.Errorf("配置仓库嵌套超过 4 层")
	}
	doc, err := config.Read(ctx, rawURL, fetch)
	if err != nil {
		if kind != Live {
			recordError(st, rawURL, err)
		}
		return nil, err
	}
	if len(doc.Lines) > 0 && len(doc.Sites) == 0 {
		var results []Result
		var firstErr error
		for _, line := range doc.Lines {
			if err := ctx.Err(); err != nil {
				if firstErr == nil {
					firstErr = err
				}
				break
			}
			lineResults, err := importDoc(ctx, st, line.URL, line.Name, fetch, kind, depth+1)
			if err != nil {
				// A live depot is a menu of playlists. One dead line
				// must not throw away the lines that did load.
				if kind != Live {
					return results, err
				}
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			results = append(results, lineResults...)
		}
		if kind == Live && len(results) == 0 {
			if firstErr != nil {
				return nil, firstErr
			}
			return nil, errors.New("这个地址里没有直播频道")
		}
		return results, nil
	}
	if kind == Live {
		if len(doc.Lives) == 0 {
			return nil, errors.New("这个地址里没有直播频道")
		}
		result := Result{Name: displayName(name, doc.URL), URL: doc.URL}
		added, err := st.AddStandaloneLiveSource(result.Name, doc.URL)
		if err != nil {
			return nil, err
		}
		if added {
			result.LiveCount = 1
		}
		return []Result{result}, nil
	}
	if kind == VOD && len(doc.Sites) == 0 {
		err := errors.New("这个地址里没有影视站点")
		recordError(st, doc.URL, err)
		return nil, err
	}
	if len(doc.Sites) == 0 && len(doc.Lives) == 0 {
		recordError(st, doc.URL, ErrNoSites)
		return nil, ErrNoSites
	}
	result := Result{Name: displayName(name, doc.URL), URL: doc.URL}
	if len(doc.Sites) > 0 {
		sites := make([]store.Site, 0, len(doc.Sites))
		for i, site := range doc.Sites {
			jar := site.Jar
			if jar == "" {
				// TVBox: a site without its own jar uses the config spider.
				jar = doc.Spider
			}
			sites = append(sites, store.Site{
				SiteKey:    site.Key,
				Name:       site.Name,
				Type:       site.Type,
				Kind:       string(site.Kind),
				API:        site.API,
				Ext:        site.Ext,
				Jar:        jar,
				Searchable: site.SearchEnabled(),
				Enabled:    true,
				SortOrder:  i,
			})
		}
		id, err := st.ImportConfig(store.Config{
			Name:    result.Name,
			URL:     doc.URL,
			Enabled: true,
			Notice:  doc.Notice,
		}, sites)
		if err != nil {
			return nil, err
		}
		result.ConfigID = id
		result.SiteCount = len(sites)
		if kind == VOD {
			return []Result{result}, nil
		}
		// Refresh this config's live sources wholesale, like its sites.
		if err := deleteConfigLives(st, id); err != nil {
			return nil, err
		}
	}
	for _, live := range doc.Lives {
		liveURL := live.URL
		if liveURL == "" && len(doc.Sites) == 0 {
			// A standalone playlist document: its own URL is the
			// fetchable playlist address.
			liveURL = doc.URL
		}
		if liveURL == "" {
			// Channels embedded in a film config have no fetchable
			// URL; the store keeps playlists by URL only
			// (schema-v1 §2.3), so embedded channels stay an
			// in-memory concern.
			continue
		}
		if result.ConfigID == 0 && liveExists(st, liveURL) {
			continue
		}
		if _, err := st.AddLiveSource(store.LiveSource{
			ConfigID:     result.ConfigID,
			Name:         live.Name,
			URL:          liveURL,
			EPGURL:       live.EPG,
			LogoTemplate: live.Logo,
			Enabled:      true,
		}); err != nil {
			return nil, err
		}
		result.LiveCount++
	}
	return []Result{result}, nil
}

// Entries rebuilds the aggregation entries of one stored config:
// enabled, non-missing sites in display order, each carrying the
// config URL identity history and favorites use.
func Entries(st *store.Store, configID int64) ([]library.Entry, error) {
	configs, err := st.ListConfigs()
	if err != nil {
		return nil, err
	}
	var cfg *store.Config
	for i := range configs {
		if configs[i].ID == configID {
			cfg = &configs[i]
			break
		}
	}
	if cfg == nil {
		return nil, store.ErrNotFound
	}
	sites, err := st.ListSites(configID, false)
	if err != nil {
		return nil, err
	}
	doc := &config.Config{URL: cfg.URL, Notice: cfg.Notice}
	entries := make([]library.Entry, 0, len(sites))
	for _, site := range sites {
		if !site.Enabled {
			continue
		}
		entries = append(entries, library.Entry{
			Site: config.Site{
				Key:        site.SiteKey,
				Name:       site.Name,
				Type:       site.Type,
				API:        site.API,
				Ext:        site.Ext,
				Jar:        site.Jar,
				Kind:       config.Kind(site.Kind),
				Searchable: searchableRaw(site.Searchable),
			},
			Config: doc,
		})
	}
	return entries, nil
}

// CurrentEntries is Entries for the current config; it returns
// store.ErrNotFound when no config is current (import guide state).
func CurrentEntries(st *store.Store) (int64, []library.Entry, error) {
	current, err := st.CurrentConfig()
	if err != nil {
		return 0, nil, err
	}
	entries, err := Entries(st, current.ID)
	return current.ID, entries, err
}

func searchableRaw(searchable bool) json.RawMessage {
	if searchable {
		return nil // omitted flag means searchable (Site.SearchEnabled)
	}
	return json.RawMessage("0")
}

func displayName(name, rawURL string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	if u, err := url.Parse(rawURL); err == nil && u.Host != "" {
		return u.Host
	}
	return rawURL
}

// recordError stores the latest failure on an already-known config row
// (refresh path); a brand-new address has no row yet and is skipped.
func recordError(st *store.Store, rawURL string, err error) {
	configs, listErr := st.ListConfigs()
	if listErr != nil {
		return
	}
	for _, cfg := range configs {
		if cfg.URL == rawURL {
			_ = st.RecordConfigError(cfg.ID, err.Error())
			return
		}
	}
}

func deleteConfigLives(st *store.Store, configID int64) error {
	lives, err := st.ListLiveSources()
	if err != nil {
		return err
	}
	for _, live := range lives {
		if live.ConfigID == configID {
			if err := st.DeleteLiveSource(live.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func liveExists(st *store.Store, rawURL string) bool {
	lives, err := st.ListLiveSources()
	if err != nil {
		return false
	}
	for _, live := range lives {
		if live.ConfigID == 0 && live.URL == rawURL {
			return true
		}
	}
	return false
}
