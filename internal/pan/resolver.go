package pan

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/logging"
)

// CheckAuth verifies the configured credentials for provider.
func CheckAuth(ctx context.Context, p Provider) (AuthStatus, error) {
	switch p {
	case ProviderQuark, ProviderUC:
		return sharedQuarkClient(p).CheckAuth(ctx)
	case ProviderAli:
		return sharedAliClient().CheckAuth(ctx)
	case ProviderBaidu:
		return sharedBaiduClient().CheckAuth(ctx)
	case Provider115:
		if DefaultCredentials().Has(p) {
			return AuthStatus{Provider: p, Valid: true, VIP: "已登录", Summary: p.Label() + "已登录"}, nil
		}
		return AuthStatus{Provider: p}, &AuthRequiredError{Provider: p}
	default:
		return AuthStatus{Provider: p}, fmt.Errorf("暂未内置 %s 解析驱动", p.Label())
	}
}

// ExpandShare expands one share link into naturally sorted video files.
func ExpandShare(ctx context.Context, ref ShareRef) ([]FileItem, error) {
	switch ref.Provider {
	case ProviderQuark, ProviderUC:
		return sharedQuarkClient(ref.Provider).ExpandShare(ctx, ref)
	case ProviderAli:
		return sharedAliClient().ExpandShare(ctx, ref)
	case ProviderBaidu:
		return sharedBaiduClient().ExpandShare(ctx, ref)
	default:
		return nil, fmt.Errorf("暂不支持直接解析%s分享链接（当前已内置夸克、UC、阿里云盘、百度网盘）", ref.Provider.Label())
	}
}

// ExpandShares expands one or more share links concurrently into catalog play lines.
// When a supported provider is not signed in yet (or anonymous expansion fails),
// it still emits a clickable play line so the user can open the detail page and
// trigger interactive official login on click.
func ExpandShares(ctx context.Context, refs []ShareRef) ([]catalog.Source, error) {
	if len(refs) == 0 {
		return nil, fmt.Errorf("没有找到可用的网盘分享链接")
	}
	creds := DefaultCredentials()
	type result struct {
		ref        ShareRef
		files      []FileItem
		needsLogin bool
		err        error
	}
	results := make([]result, len(refs))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, ref := range refs {
		wg.Add(1)
		go func(idx int, r ShareRef) {
			defer wg.Done()
			defer logging.Recover("expandPanShare", &results[idx].err)
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				results[idx] = result{ref: r, err: ctx.Err()}
				return
			}
			defer func() { <-sem }()
			if r.Provider.Supported() && !creds.Has(r.Provider) {
				results[idx] = result{ref: r, needsLogin: true}
				return
			}
			files, err := ExpandShare(ctx, r)
			if err != nil {
				if _, needAuth := AuthRequiredProvider(err); needAuth {
					results[idx] = result{ref: r, needsLogin: true, err: err}
					return
				}
			}
			results[idx] = result{ref: r, files: files, err: err}
		}(i, ref)
	}
	wg.Wait()

	var sources []catalog.Source
	counts := map[Provider]int{}
	var firstErr error
	for _, r := range results {
		if r.err != nil && !r.needsLogin {
			if firstErr == nil {
				firstErr = r.err
			}
			continue
		}
		counts[r.ref.Provider]++
		lineName := r.ref.Provider.Label()
		if counts[r.ref.Provider] > 1 {
			lineName = fmt.Sprintf("%s · %d", lineName, counts[r.ref.Provider])
		}
		if r.needsLogin {
			sources = append(sources, catalog.Source{
				Name: lineName,
				Episodes: []catalog.Episode{{
					Name: "登录" + r.ref.Provider.Label() + "后播放",
					ID:   shareEpisodeID(r.ref),
				}},
			})
			continue
		}
		eps := make([]catalog.Episode, 0, len(r.files))
		for _, f := range r.files {
			eps = append(eps, catalog.Episode{
				Name: DisplayEpisodeName(f.Name),
				ID:   EncodeEpisodeID(f),
			})
		}
		if len(eps) > 0 {
			sources = append(sources, catalog.Source{Name: lineName, Episodes: eps})
		}
	}
	if len(sources) == 0 {
		if firstErr != nil {
			return nil, firstErr
		}
		return nil, fmt.Errorf("网盘分享链接中没有可播放视频")
	}
	return sources, nil
}

func shareEpisodeID(ref ShareRef) string {
	if ref.Passcode != "" && !strings.Contains(ref.RawURL, "pwd=") {
		sep := "?"
		if strings.Contains(ref.RawURL, "?") {
			sep = "&"
		}
		return ref.RawURL + sep + "pwd=" + ref.Passcode
	}
	return ref.RawURL
}

func resolvePlaybackItem(ctx context.Context, item FileItem) (catalog.Playback, error) {
	switch item.Provider {
	case ProviderQuark, ProviderUC:
		return sharedQuarkClient(item.Provider).ResolvePlayback(ctx, item)
	case ProviderAli:
		return sharedAliClient().ResolvePlayback(ctx, item)
	case ProviderBaidu:
		return sharedBaiduClient().ResolvePlayback(ctx, item)
	default:
		return catalog.Playback{}, fmt.Errorf("暂不支持%s在线解析", item.Provider.Label())
	}
}

// ResolveEpisode resolves a pan:// episode ID or direct share URL into playback streams.
func ResolveEpisode(ctx context.Context, episodeID string) (catalog.Playback, error) {
	if item, ok := DecodeEpisodeID(episodeID); ok {
		return resolvePlaybackItem(ctx, item)
	}
	if ref, ok := ParseShareURL(episodeID); ok {
		if ref.Provider.Supported() && !DefaultCredentials().Has(ref.Provider) {
			return catalog.Playback{}, &AuthRequiredError{
				Provider: ref.Provider,
				Reason:   fmt.Sprintf("播放%s资源需要先登录账号", ref.Provider.Label()),
			}
		}
		files, err := ExpandShare(ctx, ref)
		if err != nil {
			return catalog.Playback{}, err
		}
		return resolvePlaybackItem(ctx, files[0])
	}
	return catalog.Playback{}, fmt.Errorf("无法识别的网盘分集地址")
}
