package store

import (
	"database/sql"
	"errors"
)

// History kinds (§2.4). The desktop's legacy "nas" kind is not created
// on mobile.
const (
	HistoryKindSite  = "site"
	HistoryKindMedia = "media"
	HistoryKindLocal = "local"
)

// HistoryLimit caps history rows, mirroring the desktop historyLimit.
const HistoryLimit = 200

// HistoryEndSlackSeconds: position >= duration-5 counts as watched
// (desktop historyEndSlack).
const HistoryEndSlackSeconds = 5

// History is one history/resume row (§2.4). It never carries a media
// URL: resume re-asks the source, exactly like the desktop.
type History struct {
	ID         int64
	Kind       string
	Name       string
	Pic        string
	ConfigID   int64 // 0 = none (NULL)
	SiteKey    string
	EntryKey   string
	VideoID    string
	MediaUser  string
	Line       string
	Episode    string
	Position   float64
	Duration   float64
	HomeHidden bool
	Origin     string
	FileRef    []byte // local kind: bookmark / SAF URI bytes
	CreatedAt  int64
	UpdatedAt  int64
}

const historyCols = `id, kind, name, pic, COALESCE(config_id, 0), site_key, entry_key,
	video_id, media_user, line, episode, position, duration, home_hidden, origin,
	file_ref, created_at, updated_at`

func scanHistory(row interface{ Scan(...any) error }) (History, error) {
	var h History
	var hidden int
	err := row.Scan(&h.ID, &h.Kind, &h.Name, &h.Pic, &h.ConfigID, &h.SiteKey,
		&h.EntryKey, &h.VideoID, &h.MediaUser, &h.Line, &h.Episode, &h.Position,
		&h.Duration, &hidden, &h.Origin, &h.FileRef, &h.CreatedAt, &h.UpdatedAt)
	h.HomeHidden = hidden != 0
	return h, err
}

// SaveHistory upserts one history row by its kind-specific identity
// (§2.4: site = config+site+video, media = server+account+video,
// local = video_id hash) and trims the table to HistoryLimit rows,
// oldest first. A site row whose config was deleted (config_id NULL)
// is matched on (site_key, video_id) with config_id IS NULL.
func (s *Store) SaveHistory(h History) error {
	return s.withTx(func(tx *sql.Tx) error {
		now := s.nowUnix()
		var configArg any
		if h.ConfigID != 0 {
			configArg = h.ConfigID
		}
		var where string
		var args []any
		switch h.Kind {
		case HistoryKindSite:
			if h.ConfigID != 0 {
				where = "kind = 'site' AND config_id = ? AND site_key = ? AND video_id = ?"
				args = []any{h.ConfigID, h.SiteKey, h.VideoID}
			} else {
				where = "kind = 'site' AND config_id IS NULL AND site_key = ? AND video_id = ?"
				args = []any{h.SiteKey, h.VideoID}
			}
		case HistoryKindMedia:
			where = "kind = 'media' AND site_key = ? AND media_user = ? AND video_id = ?"
			args = []any{h.SiteKey, h.MediaUser, h.VideoID}
		case HistoryKindLocal:
			where = "kind = 'local' AND video_id = ?"
			args = []any{h.VideoID}
		default:
			return errors.New("store: unknown history kind " + h.Kind)
		}
		res, err := tx.Exec(`UPDATE history SET name = ?, pic = ?, config_id = ?, entry_key = ?,
			line = ?, episode = ?, position = ?, duration = ?, home_hidden = ?, origin = ?,
			file_ref = ?, updated_at = ? WHERE `+where,
			append([]any{h.Name, h.Pic, configArg, h.EntryKey, h.Line, h.Episode,
				h.Position, h.Duration, boolInt(h.HomeHidden), h.Origin, h.FileRef, now}, args...)...)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := tx.Exec(`INSERT INTO history
				(kind, name, pic, config_id, site_key, entry_key, video_id, media_user,
				 line, episode, position, duration, home_hidden, origin, file_ref, created_at, updated_at)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				h.Kind, h.Name, h.Pic, configArg, h.SiteKey, h.EntryKey, h.VideoID,
				h.MediaUser, h.Line, h.Episode, h.Position, h.Duration,
				boolInt(h.HomeHidden), h.Origin, h.FileRef, now, now); err != nil {
				return err
			}
		}
		_, err = tx.Exec(`DELETE FROM history WHERE id NOT IN
			(SELECT id FROM history ORDER BY updated_at DESC, id DESC LIMIT ?)`, HistoryLimit)
		return err
	})
}

// ListHistory returns history rows newest first. kind "" means all.
func (s *Store) ListHistory(kind string, limit int) ([]History, error) {
	q := "SELECT " + historyCols + " FROM history"
	var args []any
	if kind != "" {
		q += " WHERE kind = ?"
		args = append(args, kind)
	}
	q += " ORDER BY updated_at DESC, id DESC"
	if limit > 0 {
		q += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []History
	for rows.Next() {
		h, err := scanHistory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// ContinueWatching returns the home-page resume list: newest first,
// unfinished (position < duration-5, or duration unknown), not hidden.
func (s *Store) ContinueWatching(limit int) ([]History, error) {
	return s.continueWatching("", nil, limit)
}

// ContinueWatchingHome includes media history for accounts still connected.
// The Jellyfin prefix is the same one used to record its playback history.
func (s *Store) ContinueWatchingHome(limit int) ([]History, error) {
	return s.continueWatching(` AND (kind != 'media' OR (position > 0 AND EXISTS (
		SELECT 1 FROM media_servers AS m
		WHERE m.enabled = 1 AND m.user_id = history.media_user AND
			((m.product = 'emby' AND m.server_id = history.site_key) OR
			 (m.product = 'jellyfin' AND 'jellyfin:' || m.server_id = history.site_key))
	)))`, nil, limit)
}

func (s *Store) continueWatching(filter string, args []any, limit int) ([]History, error) {
	query := `SELECT ` + historyCols + ` FROM history
		WHERE home_hidden = 0 AND (duration <= 0 OR position < duration - ?)` + filter +
		` ORDER BY updated_at DESC, id DESC LIMIT ?`
	args = append(append([]any{HistoryEndSlackSeconds}, args...), limit)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []History
	for rows.Next() {
		h, err := scanHistory(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// MediaHistory returns the saved position for one item on one account.
func (s *Store) MediaHistory(serverID, userID, itemID string) (History, error) {
	return scanHistory(s.db.QueryRow(`SELECT `+historyCols+` FROM history
		WHERE kind = 'media' AND site_key = ? AND media_user = ? AND video_id = ?`,
		serverID, userID, itemID))
}

// DeleteHistory removes one history row.
func (s *Store) DeleteHistory(id int64) error {
	res, err := s.db.Exec("DELETE FROM history WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// Favorite is one follow/favorite row (§2.5), deduped by NameKey.
type Favorite struct {
	ID            int64
	Name          string
	NameKey       string
	Pic           string
	ConfigID      int64 // 0 = none
	SiteKey       string
	EntryKey      string
	VideoID       string
	EpisodeCount  int
	LatestEpisode string
	CheckedAt     int64
	CreatedAt     int64
	UpdatedAt     int64
}

const favoriteCols = `id, name, name_key, pic, COALESCE(config_id, 0), site_key,
	entry_key, video_id, episode_count, latest_episode, checked_at, created_at, updated_at`

func scanFavorite(row interface{ Scan(...any) error }) (Favorite, error) {
	var f Favorite
	err := row.Scan(&f.ID, &f.Name, &f.NameKey, &f.Pic, &f.ConfigID, &f.SiteKey,
		&f.EntryKey, &f.VideoID, &f.EpisodeCount, &f.LatestEpisode, &f.CheckedAt,
		&f.CreatedAt, &f.UpdatedAt)
	return f, err
}

// AddFavorite inserts or updates a favorite, deduped by normalized
// title (desktop titleKey semantics via NameKey).
func (s *Store) AddFavorite(f Favorite) error {
	if f.NameKey == "" {
		f.NameKey = NameKey(f.Name)
	}
	var configArg any
	if f.ConfigID != 0 {
		configArg = f.ConfigID
	}
	now := s.nowUnix()
	_, err := s.db.Exec(`INSERT INTO favorites
		(name, name_key, pic, config_id, site_key, entry_key, video_id, episode_count, latest_episode, checked_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(name_key) DO UPDATE SET name = excluded.name, pic = excluded.pic,
			config_id = excluded.config_id, site_key = excluded.site_key,
			entry_key = excluded.entry_key, video_id = excluded.video_id,
			episode_count = excluded.episode_count, latest_episode = excluded.latest_episode,
			checked_at = excluded.checked_at, updated_at = excluded.updated_at`,
		f.Name, f.NameKey, f.Pic, configArg, f.SiteKey, f.EntryKey, f.VideoID,
		f.EpisodeCount, f.LatestEpisode, f.CheckedAt, now, now)
	return err
}

// RemoveFavorite deletes a favorite by normalized title.
func (s *Store) RemoveFavorite(name string) error {
	res, err := s.db.Exec("DELETE FROM favorites WHERE name_key = ?", NameKey(name))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// IsFavorite reports whether a title is favorited.
func (s *Store) IsFavorite(name string) (bool, error) {
	var n int
	err := s.db.QueryRow("SELECT COUNT(*) FROM favorites WHERE name_key = ?", NameKey(name)).Scan(&n)
	return n > 0, err
}

// ListFavorites returns favorites newest first.
func (s *Store) ListFavorites() ([]Favorite, error) {
	rows, err := s.db.Query("SELECT " + favoriteCols + " FROM favorites ORDER BY updated_at DESC, id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Favorite
	for rows.Next() {
		f, err := scanFavorite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// UpdateFavoriteCheck records a follow-check result (episode count,
// latest episode, check time) for one favorite.
func (s *Store) UpdateFavoriteCheck(nameKey string, episodeCount int, latestEpisode string, checkedAt int64) error {
	res, err := s.db.Exec(`UPDATE favorites SET episode_count = ?, latest_episode = ?,
		checked_at = ?, updated_at = ? WHERE name_key = ?`,
		episodeCount, latestEpisode, checkedAt, s.nowUnix(), nameKey)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
