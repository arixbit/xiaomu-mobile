package app

import (
	"context"
	"log/slog"

	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/iptv"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// --- 直播 ---

// LiveChannel is one playable channel with its source attribution
// and favorite mark.
type LiveChannel struct {
	SourceID   int64
	SourceName string
	Channel    iptv.Channel
	Favorite   bool
}

// LiveGroup is one channel group in first-seen order (the desktop
// sidebar order), channels in playlist order.
type LiveGroup struct {
	Name     string
	Channels []LiveChannel
}

// LiveSourceFailure is one live source that could not be loaded; the
// rest of the result still stands.
type LiveSourceFailure struct {
	SourceID   int64
	SourceName string
	Err        error
}

// LiveResult is the live page's channel load: grouped channels plus
// per-source failures for display.
type LiveResult struct {
	Groups []LiveGroup
	Failed []LiveSourceFailure
}

// LiveSources returns the live playlist sources in scope: the
// current config's plus standalone user imports, in display order.
func (s *Service) LiveSources() ([]store.LiveSource, error) {
	if s.store == nil {
		return nil, nil
	}
	var currentID int64
	if current, err := s.store.CurrentConfig(); err == nil {
		currentID = current.ID
	}
	sources, err := s.store.ListLiveSources()
	if err != nil {
		return nil, err
	}
	out := make([]store.LiveSource, 0, len(sources))
	for _, source := range sources {
		if source.ConfigID == 0 || source.ConfigID == currentID {
			out = append(out, source)
		}
	}
	return out, nil
}

// LiveChannels loads and parses every enabled in-scope live source
// (config.LivePlaylist: fetch → M3U/TXT parse, logo template and
// header merge included), marking favorites. One source failing
// never discards the others: failures land in Result.Failed and are
// logged once each.
func (s *Service) LiveChannels(ctx context.Context) (LiveResult, error) {
	var result LiveResult
	if s.store == nil {
		return result, nil
	}
	sources, err := s.LiveSources()
	if err != nil {
		return result, err
	}
	favorites, err := s.store.ListLiveFavorites(0)
	if err != nil {
		return result, err
	}
	favoriteSet := make(map[liveFavoriteKey]bool, len(favorites))
	for _, f := range favorites {
		favoriteSet[liveFavoriteKey{f.LiveSourceID, f.ChannelName, f.GroupName}] = true
	}
	groupIndex := map[string]int{}
	for _, source := range sources {
		if !source.Enabled {
			continue
		}
		playlist, err := config.LivePlaylist(ctx, iptv.Source{
			Name: source.Name,
			URL:  source.URL,
			EPG:  source.EPGURL,
			Logo: source.LogoTemplate,
		}, s.fetch)
		if err != nil {
			result.Failed = append(result.Failed, LiveSourceFailure{
				SourceID: source.ID, SourceName: source.Name, Err: err,
			})
			logging.Warn(ctx, "live source load failed",
				slog.String("source", source.Name),
				slog.Int64("live_source_id", source.ID),
				logging.Err(err))
			continue
		}
		for _, channel := range playlist.Channels {
			live := LiveChannel{
				SourceID:   source.ID,
				SourceName: source.Name,
				Channel:    channel,
				Favorite:   favoriteSet[liveFavoriteKey{source.ID, channel.Name, channel.Group}],
			}
			idx, ok := groupIndex[channel.Group]
			if !ok {
				idx = len(result.Groups)
				groupIndex[channel.Group] = idx
				result.Groups = append(result.Groups, LiveGroup{Name: channel.Group})
			}
			result.Groups[idx].Channels = append(result.Groups[idx].Channels, live)
		}
	}
	return result, nil
}

type liveFavoriteKey struct {
	sourceID int64
	channel  string
	group    string
}

// LiveFavorites returns all favorited channels.
func (s *Service) LiveFavorites() ([]store.LiveFavorite, error) {
	if s.store == nil {
		return nil, nil
	}
	return s.store.ListLiveFavorites(0)
}

// AddLiveFavorite favorites one channel (re-adding is a no-op).
func (s *Service) AddLiveFavorite(sourceID int64, channelName, groupName string) error {
	if s.store == nil {
		return ErrNoStore
	}
	return s.store.AddLiveFavorite(store.LiveFavorite{
		LiveSourceID: sourceID,
		ChannelName:  channelName,
		GroupName:    groupName,
	})
}

// RemoveLiveFavorite unfavorites one channel.
func (s *Service) RemoveLiveFavorite(sourceID int64, channelName, groupName string) error {
	if s.store == nil {
		return ErrNoStore
	}
	return s.store.RemoveLiveFavorite(sourceID, channelName, groupName)
}
