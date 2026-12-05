package jarspider

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/httpx"
)

// newBridge is the seam tests replace with a fake.
var newBridge = NewBridge

// Session owns one jar spider instance behind the native bridge. Its
// methods serialize access: a Spider instance is not thread-safe.
type Session struct {
	mu     sync.Mutex
	bridge Bridge
	handle string
	home   catalog.Page
}

// Open downloads (or reuses the cached copy of) the site's spider jar,
// creates the spider through the bridge and reads its categories.
func Open(ctx context.Context, site config.Site, assets string) (*Session, []catalog.Category, error) {
	if site.Kind != config.KindCSP {
		return nil, nil, fmt.Errorf("jarspider: unsupported site kind %s", site.Kind)
	}
	jarRef := strings.TrimSpace(site.Jar)
	if jarRef == "" {
		return nil, nil, fmt.Errorf("jarspider: 站点没有配置 spider jar")
	}
	jarPath, err := fetchJar(ctx, jarRef, assets)
	if err != nil {
		return nil, nil, err
	}
	bridge, err := newBridge()
	if err != nil {
		return nil, nil, fmt.Errorf("jarspider: 当前平台没有 jar 桥：%w", err)
	}
	handle, err := bridge.Create(jarPath, apiClass(site.API), site.Ext)
	if err != nil {
		return nil, nil, fmt.Errorf("jarspider: 创建蜘蛛 %s 失败：%w", site.API, err)
	}
	s := &Session{bridge: bridge, handle: handle}
	raw, err := s.call(ctx, "home", map[string]any{"filter": true})
	if err != nil {
		s.Close()
		return nil, nil, err
	}
	var doc struct {
		Class []catalog.Category `json:"class"`
	}
	if err := json.Unmarshal([]byte(raw), &doc); err != nil {
		s.Close()
		return nil, nil, fmt.Errorf("jarspider: 读取分类失败：%w", err)
	}
	if page, err := catalog.DecodePage([]byte(raw), 1); err == nil {
		s.home = page
	}
	return s, doc.Class, nil
}

// apiClass turns a TVBox api value ("csp_XPath") into the spider class
// simple name ("XPath"). A value without the prefix is used as-is.
func apiClass(api string) string {
	return strings.TrimPrefix(strings.TrimSpace(api), "csp_")
}

func (s *Session) call(ctx context.Context, method string, args map[string]any) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out, err := s.bridge.Call(s.handle, method, string(raw))
	if err != nil {
		return "", fmt.Errorf("jarspider: %s 失败：%w", method, err)
	}
	return out, nil
}

// Home returns the recommendations captured at Open.
func (s *Session) Home(ctx context.Context) (catalog.Page, error) {
	if err := ctx.Err(); err != nil {
		return catalog.Page{}, err
	}
	return s.home, nil
}

// Category reads one page of a category.
func (s *Session) Category(ctx context.Context, id string, page int) (catalog.Page, error) {
	raw, err := s.call(ctx, "category", map[string]any{
		"tid": id, "pg": strconv.Itoa(page), "filter": false, "extend": map[string]string{},
	})
	if err != nil {
		return catalog.Page{}, err
	}
	return catalog.DecodePage([]byte(raw), page)
}

// Search searches this site for a title.
func (s *Session) Search(ctx context.Context, query string, page int) (catalog.Page, error) {
	raw, err := s.call(ctx, "search", map[string]any{"key": query, "quick": false, "pg": strconv.Itoa(page)})
	if err != nil {
		return catalog.Page{}, err
	}
	return catalog.DecodePage([]byte(raw), page)
}

// Detail reads every playback source and episode for the chosen video.
func (s *Session) Detail(ctx context.Context, id string) (catalog.Detail, error) {
	raw, err := s.call(ctx, "detail", map[string]any{"ids": []string{id}})
	if err != nil {
		return catalog.Detail{}, err
	}
	detail, found, err := catalog.DecodeDetail([]byte(raw))
	if err != nil {
		return catalog.Detail{}, fmt.Errorf("jarspider: 读取详情失败：%w", err)
	}
	if !found {
		return catalog.Detail{}, fmt.Errorf("站点没有返回影片详情")
	}
	if len(detail.Sources) == 0 {
		return catalog.Detail{}, fmt.Errorf("此影片没有可播放分集，请换一部影片或站点")
	}
	return detail, nil
}

// Play reads an episode result; the application resolves pages before playback.
func (s *Session) Play(ctx context.Context, source string, episode catalog.Episode) (catalog.Playback, error) {
	raw, err := s.call(ctx, "player", map[string]any{
		"flag": source, "id": episode.ID, "vipFlags": []string{},
	})
	if err != nil {
		return catalog.Playback{}, err
	}
	return catalog.ReadPlayback(raw)
}

// Close destroys the spider instance.
func (s *Session) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.handle != "" {
		_ = s.bridge.Destroy(s.handle)
		s.handle = ""
	}
}

// fetchJar resolves a TVBox spider reference ("<url>;md5;<hex>") to a
// local file under <assets>/jars, downloading and verifying on first use.
func fetchJar(ctx context.Context, ref, assets string) (string, error) {
	rawURL, wantMD5 := ref, ""
	if i := strings.Index(ref, ";md5;"); i >= 0 {
		rawURL, wantMD5 = ref[:i], strings.TrimSpace(ref[i+5:])
	}
	if assets == "" {
		return "", fmt.Errorf("jarspider: 没有可用的缓存目录")
	}
	dir := filepath.Join(assets, "jars")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	name := wantMD5
	if name == "" {
		sum := md5.Sum([]byte(rawURL))
		name = hex.EncodeToString(sum[:])
	}
	path := filepath.Join(dir, name+".jar")
	if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
		if wantMD5 == "" || md5Hex(data) == wantMD5 {
			return path, nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := httpx.NewClient(60 * time.Second).Do(req)
	if err != nil {
		return "", fmt.Errorf("jarspider: 下载 spider jar 失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("jarspider: 下载 spider jar 失败：HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return "", err
	}
	if wantMD5 != "" && md5Hex(data) != wantMD5 {
		return "", fmt.Errorf("jarspider: spider jar 校验失败（md5 不符）")
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, path); err != nil {
		return "", err
	}
	return path, nil
}

func md5Hex(data []byte) string {
	sum := md5.Sum(data)
	return hex.EncodeToString(sum[:])
}
