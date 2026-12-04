package app

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/arixbit/xiaomu-mobile/internal/danmaku"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

// Episode matching for danmaku, ported from the desktop's
// cmd/xiaomu/danmaku.go so both ends pick the same candidate: title
// and episode must both match before automatic loading, same-title
// multi-platform duplicates collapse to the first, and variety
// sub-cuts （正片 vs 加更/纯享/花絮， 上/下 parts) narrow by tag.
// parseLocalDanmakuMeta (local-file name parsing) stays with the
// desktop for now; the service layer receives title/episode from
// the playing item.

var (
	danmakuEpisodeNumber   = regexp.MustCompile(`(?i)^(?:第\s*|ep(?:isode)?\s*|e\s*)?0*([0-9]+)(?:\s*[集话話期]|\s*[:：._-]|\s|$)`)
	danmakuNamedEpisode    = regexp.MustCompile(`第\s*0*([0-9]+)\s*[集话話期]`)
	danmakuChineseEpisode  = regexp.MustCompile(`第\s*([一二三四五六七八九十两百零〇]+)\s*[集话話期]`)
	danmakuTaggedEpisode   = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:s[0-9]+[\s._-]*)?(?:ep(?:isode)?[\s._-]*|e\s*)0*([0-9]+)(?:[^a-z0-9]|$)`)
	danmakuLeadingTag      = regexp.MustCompile(`^(?:\s*]+】\s*)+`)
	danmakuDatePattern     = regexp.MustCompile(`(?:^|[^0-9])((?:19|20)[0-9]{2})[-./]?([01][0-9])[-./]?([0-3][0-9])(?:$|[^0-9])`)
	danmakuLeadingDate     = regexp.MustCompile(`^(?:19|20)[0-9]{2}[-./]?[01][0-9][-./]?[0-3][0-9](?:$|[^0-9])`)
	danmakuPartAfterMarker = regexp.MustCompile(`(?:第\s*(?:[0-9]+|[一二三四五六七八九十两百零〇]+)\s*[集话話期]|(?:19|20)[0-9]{2}[-./]?[01][0-9][-./]?[0-3][0-9]\s*期?)\s*[（(\[]?\s*([上中下])\s*[)）\]]?(?:$|[\s：:·._\-（(【\[纯加特花会先])`)
	danmakuPartStandalone  = regexp.MustCompile(`(?:^|[\s（(\[])([上中下])(?:期|集|篇|部|半部)?(?:[)）\]]|$)`)
	danmakuYearSuffix      = regexp.MustCompile(`\s*[（(]([0-9]{4})[)）]\s*$`)
	danmakuYearPattern     = regexp.MustCompile(`\b(19[0-9]{2}|20[0-9]{2})\b`)
	danmakuProviderSuffix  = regexp.MustCompile(`(?i)\s*]+】\s*from\s+[a-z0-9_-]+\s*$`)
)

func danmakuNumber(name string) int {
	if parts := danmakuNamedEpisode.FindStringSubmatch(name); len(parts) == 2 {
		number, _ := strconv.Atoi(parts[1])
		return number
	}
	if parts := danmakuChineseEpisode.FindStringSubmatch(name); len(parts) == 2 {
		if number, ok := danmaku.ParseChineseInt(parts[1]); ok {
			return number
		}
	}
	if parts := danmakuTaggedEpisode.FindStringSubmatch(name); len(parts) == 2 {
		number, _ := strconv.Atoi(parts[1])
		return number
	}
	stripped := strings.TrimSpace(danmakuLeadingTag.ReplaceAllString(name, ""))
	if danmakuLeadingDate.MatchString(stripped) {
		return 0
	}
	if parts := danmakuEpisodeNumber.FindStringSubmatch(stripped); len(parts) == 2 {
		number, _ := strconv.Atoi(parts[1])
		return number
	}
	return 0
}

func danmakuDateKey(name string) string {
	m := danmakuDatePattern.FindStringSubmatch(name)
	if len(m) != 4 {
		return ""
	}
	month, _ := strconv.Atoi(m[2])
	day, _ := strconv.Atoi(m[3])
	if month < 1 || month > 12 || day < 1 || day > 31 {
		return ""
	}
	return m[1] + m[2] + m[3]
}

func danmakuPartTag(name string) string {
	stripped := strings.TrimSpace(danmakuLeadingTag.ReplaceAllString(name, ""))
	if m := danmakuPartAfterMarker.FindStringSubmatch(stripped); len(m) == 2 {
		return m[1]
	}
	if m := danmakuPartStandalone.FindStringSubmatch(stripped); len(m) == 2 {
		return m[1]
	}
	return ""
}

func danmakuCutTag(name string) string {
	lower := strings.ToLower(strings.TrimSpace(danmakuLeadingTag.ReplaceAllString(name, "")))
	for _, rule := range []struct {
		tag      string
		keywords []string
	}{
		{"预告", []string{"预告", "片花", "抢先看"}},
		{"纯享", []string{"纯享", "直拍"}},
		{"加更", []string{"加更"}},
		{"会员版", []string{"会员版", "plus"}},
		{"先导", []string{"先导", "超前"}},
		{"花絮", []string{"花絮", "幕后", "未播", "彩蛋", "vlog"}},
		{"特辑", []string{"特辑", "企划", "衍生", "专访", "回顾", "番外", "特别篇"}},
	} {
		for _, kw := range rule.keywords {
			if strings.Contains(lower, kw) {
				return rule.tag
			}
		}
	}
	return ""
}

// filterDanmakuEpisodes keeps only the requested episode number;
// unnumbered variety installments fall back to the full list
// (fellBack) so the user can pick by date.
func filterDanmakuEpisodes(episodes []danmaku.Episode, number int) (filtered []danmaku.Episode, fellBack bool) {
	if number <= 0 || len(episodes) == 0 {
		return episodes, false
	}
	matched := make([]danmaku.Episode, 0, len(episodes))
	hasUnnumberedVariety := false
	for _, candidate := range episodes {
		epNum := danmakuNumber(candidate.Name)
		if epNum == number {
			matched = append(matched, candidate)
		} else if epNum == 0 && (strings.Contains(candidate.Anime, "") || danmakuDateKey(candidate.Name) != "") {
			hasUnnumberedVariety = true
		}
	}
	if len(matched) > 0 {
		return matched, false
	}
	if hasUnnumberedVariety {
		return episodes, true
	}
	return nil, false
}

// danmakuTitleKey is the desktop's titleKey (store.NameKey, same
// semantics) over the season-normalized title.
func danmakuTitleKey(name string) string {
	return strings.Join(strings.Fields(store.NameKey(danmaku.NormalizeSeasonTitle(name))), "")
}

func danmakuExtractYear(raw string) string {
	if m := danmakuYearSuffix.FindStringSubmatch(raw); len(m) == 2 {
		return m[1]
	}
	if m := danmakuYearPattern.FindStringSubmatch(raw); len(m) == 2 {
		return m[1]
	}
	return ""
}

func isFeatureEpisodeName(candidateName, title string) bool {
	stripped := strings.TrimSpace(danmakuLeadingTag.ReplaceAllString(candidateName, ""))
	if stripped == "" {
		return false
	}
	if strings.Contains(stripped, "正片") {
		return true
	}
	base := danmakuTitleKey(danmakuYearSuffix.ReplaceAllString(stripped, ""))
	return base != "" && base == danmakuTitleKey(danmakuYearSuffix.ReplaceAllString(title, ""))
}

// matchDanmakuEpisodeWithMeta is the desktop matcher verbatim: a
// title and episode must match before automatic loading; when a
// compatible service lists the same edition on multiple platforms,
// the first result wins; a manual selection's series (preferred)
// wins for subsequent episodes.
func matchDanmakuEpisodeWithMeta(episodes []danmaku.Episode, title, detailYear, name string, index int, singleEpisode bool, preferred string) (danmaku.Episode, bool) {
	key := danmakuTitleKey(danmakuYearSuffix.ReplaceAllString(title, ""))
	number := danmakuNumber(name)
	dateKey := danmakuDateKey(name)
	partTag := danmakuPartTag(name)
	cutTag := danmakuCutTag(name)
	type matchedCandidate struct {
		episode danmaku.Episode
		series  string
		year    string
	}
	var matches []matchedCandidate
	for _, episode := range episodes {
		series := danmakuProviderSuffix.ReplaceAllString(episode.Anime, "")
		if preferred != "" {
			if episode.AnimeID != preferred {
				continue
			}
		} else if danmakuTitleKey(danmakuYearSuffix.ReplaceAllString(series, "")) != key {
			continue
		}
		candidateNumber := danmakuNumber(episode.Name)
		candidateDate := danmakuDateKey(episode.Name)
		same := strings.TrimSpace(episode.Name) == strings.TrimSpace(name)
		if number > 0 {
			same = candidateNumber == number
		} else if dateKey != "" {
			same = candidateDate == dateKey
		} else if !same {
			if singleEpisode && (candidateNumber == 1 || isFeatureEpisodeName(episode.Name, title)) {
				same = true
			} else if index >= 0 && candidateNumber > 0 {
				same = candidateNumber == index+1
			}
		}
		if !same {
			continue
		}
		seriesKey := danmakuTitleKey(series)
		duplicatePlatform := false
		if preferred == "" && danmakuProviderSuffix.MatchString(episode.Anime) {
			for _, prev := range matches {
				if prev.series == seriesKey && prev.episode.Anime != episode.Anime && danmakuProviderSuffix.MatchString(prev.episode.Anime) &&
					danmakuCutTag(prev.episode.Name) == danmakuCutTag(episode.Name) &&
					danmakuPartTag(prev.episode.Name) == danmakuPartTag(episode.Name) {
					duplicatePlatform = true
					break
				}
			}
		}
		if duplicatePlatform {
			continue
		}
		matches = append(matches, matchedCandidate{
			episode: episode,
			series:  seriesKey,
			year:    danmakuExtractYear(series),
		})
	}
	if len(matches) == 1 {
		return matches[0].episode, true
	}
	if len(matches) > 1 && preferred == "" && detailYear != "" {
		var narrowed []matchedCandidate
		for _, m := range matches {
			if m.year == detailYear {
				narrowed = append(narrowed, m)
			}
		}
		if len(narrowed) > 0 {
			matches = narrowed
		}
	}
	if len(matches) == 1 {
		return matches[0].episode, true
	}
	// Narrow variety sub-cuts (main episode vs 加更/纯享/花絮) and upper/lower parts
	// when multiple installments share the same episode number or air date.
	if len(matches) > 1 {
		var cutNarrowed []matchedCandidate
		for _, m := range matches {
			if danmakuCutTag(m.episode.Name) == cutTag {
				cutNarrowed = append(cutNarrowed, m)
			}
		}
		if len(cutNarrowed) > 0 {
			matches = cutNarrowed
		}
	}
	if len(matches) == 1 {
		return matches[0].episode, true
	}
	if len(matches) > 1 && partTag != "" {
		var partNarrowed []matchedCandidate
		for _, m := range matches {
			if danmakuPartTag(m.episode.Name) == partTag {
				partNarrowed = append(partNarrowed, m)
			}
		}
		if len(partNarrowed) == 1 {
			return partNarrowed[0].episode, true
		}
	}
	return danmaku.Episode{}, false
}
