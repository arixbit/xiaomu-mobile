package main

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/videoplayer"
	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/catalog"
	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/jarspider"
	"github.com/arixbit/xiaomu-mobile/internal/library"
	"github.com/arixbit/xiaomu-mobile/internal/playback"
	"github.com/arixbit/xiaomu-mobile/internal/proxy"
	"github.com/arixbit/xiaomu-mobile/internal/secrets"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func stubJarHooks(t *testing.T, platform string,
	trusted func(*app.Service, string) bool,
	prepare func(*app.Service, context.Context, string) (string, error),
	trust func(*app.Service, string, string) error,
) {
	t.Helper()
	prevPlat := jarPlatform
	prevTimeout := jarPrepareTimeout
	prevTrusted := jarTrustedCheck
	prevPrepare := jarPrepareCall
	prevTrust := jarTrustCall
	jarPlatform = func() string { return platform }
	if trusted != nil {
		jarTrustedCheck = trusted
	}
	if prepare != nil {
		jarPrepareCall = prepare
	}
	if trust != nil {
		jarTrustCall = trust
	}
	t.Cleanup(func() {
		jarPlatform = prevPlat
		jarPrepareTimeout = prevTimeout
		jarTrustedCheck = prevTrusted
		jarPrepareCall = prevPrepare
		jarTrustCall = prevTrust
	})
}

func waitUI(t *testing.T, tt *ui.Tester, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("timed out waiting for UI state")
}

func TestJarSourceSummaryAndDigestFormat(t *testing.T) {
	const raw = "https://user:secretpass@cdn.example.com:8443/private-token/dir/demo.jar?token=abc123&sig=xyz#frag;md5;0123456789abcdef0123456789abcdef"
	got := jarSourceSummary(raw)
	if got != "https://cdn.example.com:8443 · demo.jar" {
		t.Fatalf("jarSourceSummary = %q", got)
	}
	for _, leak := range []string{"user", "secretpass", "private-token", "token", "abc123", "sig", "xyz", "frag", "md5", "0123456789"} {
		if strings.Contains(got, leak) {
			t.Fatalf("jarSourceSummary leaked %q in %q", leak, got)
		}
	}
	if got := jarSourceSummary("https://example.com/opaque-secret-token"); got != "https://example.com" {
		t.Fatalf("non-jar basename should be hidden: %q", got)
	}
	if got := jarSourceSummary("file:///etc/passwd"); got != "未知来源" {
		t.Fatalf("non-http URL = %q", got)
	}
	const hex64 = "0123456789abcdef0123456789abcdefabcdef0123456789abcdef0123456789"
	wantDigest := "01234567 89abcdef 01234567 89abcdef\nabcdef01 23456789 abcdef01 23456789"
	if got := formatJarDigest(strings.ToUpper(hex64)); got != wantDigest {
		t.Fatalf("formatJarDigest = %q, want %q", got, wantDigest)
	}
}

func TestJarErrorTextNeverLeaksURL(t *testing.T) {
	if got := jarErrorText(context.Canceled, "android"); got != "" {
		t.Fatalf("canceled = %q", got)
	}
	if got := jarErrorText(context.DeadlineExceeded, "android"); !strings.Contains(got, "超时") {
		t.Fatalf("timeout = %q", got)
	}
	if got := jarErrorText(jarspider.ErrUntrusted, "android"); !strings.Contains(got, "重新准备") {
		t.Fatalf("untrusted = %q", got)
	}
	if got := jarErrorText(errors.ErrUnsupported, "ios"); got != "iOS 不支持 JAR 源" {
		t.Fatalf("ios unsupported = %q", got)
	}
	if got := jarErrorText(errors.New("下载 JAR 失败（HTTP 404）"), "android"); got != "下载 JAR 失败（HTTP 404）" {
		t.Fatalf("safe http status = %q", got)
	}
	raw := errors.New(`Get "https://user:pass@example.com/a.jar?token=secret": dial tcp failed`)
	got := jarErrorText(raw, "android")
	for _, leak := range []string{"user", "pass", "example.com", "token", "secret", "dial tcp"} {
		if strings.Contains(got, leak) {
			t.Fatalf("jarErrorText leaked %q in %q", leak, got)
		}
	}
}

func TestEpisodeRequestCarriesJarAssets(t *testing.T) {
	dir := t.TempDir()
	svc := app.NewService(&app.App{Dir: dir})
	wantAssets := filepath.Join(dir, "assets")
	if svc.JarAssets() != wantAssets {
		t.Fatalf("JarAssets = %q, want %q", svc.JarAssets(), wantAssets)
	}
	parsers := []config.Parser{{Name: "p1", URL: "https://example.com/p"}}
	s := &shell{svc: svc}
	for _, kind := range []config.Kind{config.KindCSP, config.KindJSON} {
		p := &playerState{
			sources: []detailSource{{
				configID: 7,
				videoID:  "vid-1",
				entry: library.Entry{
					Site:   config.Site{Key: "site-a", Kind: kind, Jar: "https://example.com/demo.jar"},
					Config: &config.Config{Parsers: parsers},
				},
			}},
			detail: catalog.Detail{Sources: []catalog.Source{{Name: "线路一"}}},
		}
		ep := catalog.Episode{Name: "第1集", ID: "ep-1"}
		req, vid := s.episodeRequest(p, ep)
		if req.Assets != wantAssets || req.ConfigID != 7 || req.Line != "线路一" ||
			req.Episode != ep || req.Entry.Site.Kind != kind || len(req.Parsers) != 1 || vid != "vid-1" {
			t.Fatalf("kind %q: req = %+v, vid = %q", kind, req, vid)
		}
	}
	reqNilSvc, _ := (&shell{}).episodeRequest(&playerState{}, catalog.Episode{ID: "ep"})
	if reqNilSvc.Assets != "" {
		t.Fatalf("nil service Assets = %q", reqNilSvc.Assets)
	}
}

func TestJarSitesRenderNeverCallsJarTrusted(t *testing.T) {
	stubJarHooks(t, "android",
		func(*app.Service, string) bool {
			t.Fatal("render must not call JarTrusted")
			return false
		},
		nil, nil,
	)
	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sites = []store.Site{
		{ID: 1, ConfigID: 1, SiteKey: "csp1", Name: "甲站", Kind: string(config.KindCSP), Jar: "https://example.com/a.jar", Enabled: true},
		{ID: 2, ConfigID: 1, SiteKey: "json1", Name: "乙站", Kind: string(config.KindJSON), Enabled: true},
	}
	s.settings.jarTrusted = map[string]bool{"https://example.com/a.jar": false}
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText("甲站") || !tt.HasText("JAR") || !tt.HasText("未授权") || !tt.HasText("授权") || !tt.HasText("乙站") {
		t.Fatal("missing expected JAR / non-JAR site rendering")
	}
}

func TestLoadSitesBatchReadsDeduplicatedJarTrust(t *testing.T) {
	st, err := store.OpenWithSecrets(filepath.Join(t.TempDir(), "test.db"), secrets.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	const refA = "https://example.com/a.jar"
	const refB = "https://example.com/b.jar"
	cfgID, err := st.ImportConfig(store.Config{Name: "测试配置", URL: "https://example.com/c.json", Enabled: true}, []store.Site{
		{SiteKey: "a1", Name: "包A站点1", Kind: string(config.KindCSP), API: "csp_A1", Jar: refA, Enabled: true},
		{SiteKey: "a2", Name: "包A站点2", Kind: string(config.KindCSP), API: "csp_A2", Jar: refA, Enabled: false},
		{SiteKey: "b1", Name: "包B站点", Kind: string(config.KindCSP), API: "csp_B1", Jar: refB, Enabled: true},
		{SiteKey: "j1", Name: "普通站点", Kind: string(config.KindJSON), API: "https://example.com/api", Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	calls := map[string]int{}
	stubJarHooks(t, "android",
		func(_ *app.Service, ref string) bool {
			mu.Lock()
			calls[ref]++
			mu.Unlock()
			return ref == refA
		},
		nil, nil,
	)

	s := fakeShell()
	s.svc = app.NewService(&app.App{Store: st, Dir: t.TempDir()})
	s.serversRead = true
	s.tab = tabSettings
	s.settings.configs = []configRow{{ID: cfgID, Name: "测试配置", IsCurrent: true}}
	s.settings.siteCounts = map[int64]int{cfgID: 4}
	s.settings.sheet = setSheetSources

	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("站点 ›"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return !s.settings.sitesLoading && len(s.settings.sites) == 4 })
	mu.Lock()
	defer mu.Unlock()
	if calls[refA] != 1 || calls[refB] != 1 || len(calls) != 2 {
		t.Fatalf("expected deduplicated batch calls, got %+v", calls)
	}
	if !s.settings.jarTrusted[refA] || s.settings.jarTrusted[refB] {
		t.Fatalf("jarTrusted = %+v", s.settings.jarTrusted)
	}
	if !tt.HasText("已授权") || !tt.HasText("检查更新") || !tt.HasText("未授权") || !tt.HasText("授权") {
		t.Fatal("rendered trust states missing after loadSites")
	}
}

func TestAndroidJarAuthorizeFlowRefreshesSamePackageAndPreservesSwitches(t *testing.T) {
	const (
		ref    = "https://user:pass@example.com/secret/fan.jar?token=leakme;md5;0123456789abcdef0123456789abcdef"
		digest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)
	var mu sync.Mutex
	trusted := map[string]bool{}
	var trustCalls []string

	stubJarHooks(t, "android",
		func(_ *app.Service, r string) bool {
			mu.Lock()
			defer mu.Unlock()
			return trusted[r]
		},
		func(_ *app.Service, _ context.Context, r string) (string, error) {
			if r != ref {
				return "", errors.New("wrong ref")
			}
			return digest, nil
		},
		func(_ *app.Service, r, d string) error {
			mu.Lock()
			defer mu.Unlock()
			trustCalls = append(trustCalls, r+"|"+d)
			trusted[r] = true
			return nil
		},
	)

	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sites = []store.Site{
		{ID: 10, ConfigID: 1, SiteKey: "s1", Name: "同包一", Kind: string(config.KindCSP), Jar: ref, Enabled: true},
		{ID: 11, ConfigID: 1, SiteKey: "s2", Name: "同包二", Kind: string(config.KindCSP), Jar: ref, Enabled: false},
		{ID: 12, ConfigID: 1, SiteKey: "j1", Name: "普通源", Kind: string(config.KindJSON), Enabled: true},
	}
	s.settings.jarTrusted = map[string]bool{ref: false}

	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("授权"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return s.settings.jarAuth != nil && s.settings.jarAuth.digest == digest })
	if len(trustCalls) != 0 {
		t.Fatal("TrustJar must not run before explicit confirmation")
	}
	if !tt.HasText("确认信任此 JAR 包") || !tt.HasText("来源：https://example.com · fan.jar") || !tt.HasText("aaaaaaaa aaaaaaaa aaaaaaaa aaaaaaaa") {
		t.Fatal("confirmation card missing safe source or digest")
	}
	for _, leak := range []string{"user", "pass", "secret", "token", "leakme", "0123456789abcdef"} {
		if tt.HasText(leak) {
			t.Fatalf("UI leaked sensitive string %q", leak)
		}
	}

	if err := tt.Click("同意并信任"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return s.settings.jarAuth == nil && s.settings.jarTrusted[ref] })
	if len(trustCalls) != 1 || trustCalls[0] != ref+"|"+digest {
		t.Fatalf("trustCalls = %+v", trustCalls)
	}
	if tt.HasText("未授权") || !tt.HasText("已授权") || !tt.HasText("检查更新") {
		t.Fatal("same-package sites did not refresh to trusted")
	}
	if !s.settings.sites[0].Enabled || s.settings.sites[1].Enabled {
		t.Fatal("authorizing JAR must preserve each site's original enabled switch")
	}
}

func TestAndroidJarCancelAndTimeoutDoNotTrust(t *testing.T) {
	const (
		ref    = "https://example.com/slow.jar"
		digest = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	trustCalled := false
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	var mode string

	stubJarHooks(t, "android",
		func(*app.Service, string) bool { return false },
		func(_ *app.Service, ctx context.Context, _ string) (string, error) {
			switch mode {
			case "cancel":
				started <- ctx
				<-ctx.Done()
				return "", ctx.Err()
			case "timeout":
				<-ctx.Done()
				return "", ctx.Err()
			default:
				return digest, nil
			}
		},
		func(*app.Service, string, string) error {
			trustCalled = true
			return nil
		},
	)
	close(release)

	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sites = []store.Site{
		{ID: 1, ConfigID: 1, SiteKey: "s1", Name: "慢包", Kind: string(config.KindCSP), Jar: ref, Enabled: true},
	}

	// 1. Cancel during prepare.
	mode = "cancel"
	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("授权"); err != nil {
		t.Fatal(err)
	}
	ctx := <-started
	if !tt.HasText("正在下载并校验 JAR 包…") {
		t.Fatal("missing preparing state")
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if ctx.Err() != context.Canceled || s.settings.jarAuth != nil {
		t.Fatal("cancel did not cancel PrepareJar context")
	}

	// 2. Cancel on confirmation card.
	mode = "confirm"
	if err := tt.Click("授权"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return s.settings.jarAuth != nil && s.settings.jarAuth.digest == digest })
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if s.settings.jarAuth != nil || s.settings.jarTrusted[ref] || trustCalled {
		t.Fatal("cancelling confirmation must not trust JAR")
	}

	// 3. Prepare timeout.
	mode = "timeout"
	jarPrepareTimeout = 15 * time.Millisecond
	if err := tt.Click("授权"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool {
		return s.settings.jarAuth != nil && !s.settings.jarAuth.preparing && s.settings.jarAuth.err != ""
	})
	if !tt.HasText("准备 JAR 超时，请检查网络后重试") || !tt.HasText("重试") || trustCalled {
		t.Fatal("timeout error state missing or unexpectedly trusted")
	}
}

func TestAndroidJarSwitchAndBackPreventMisauthorization(t *testing.T) {
	const (
		refA    = "https://example.com/a.jar"
		refB    = "https://example.com/b.jar"
		digestA = "1111111111111111111111111111111111111111111111111111111111111111"
		digestB = "2222222222222222222222222222222222222222222222222222222222222222"
	)
	startedA := make(chan context.Context, 2)
	releaseA := make(chan struct{})
	doneA := make(chan struct{}, 2)
	var mu sync.Mutex
	trusted := map[string]bool{}
	var trustCalls []string

	stubJarHooks(t, "android",
		func(_ *app.Service, r string) bool {
			mu.Lock()
			defer mu.Unlock()
			return trusted[r]
		},
		func(_ *app.Service, ctx context.Context, r string) (string, error) {
			if r == refA {
				startedA <- ctx
				<-releaseA
				doneA <- struct{}{}
				return digestA, nil
			}
			return digestB, nil
		},
		func(_ *app.Service, r, d string) error {
			mu.Lock()
			defer mu.Unlock()
			trustCalls = append(trustCalls, r+"|"+d)
			trusted[r] = true
			return nil
		},
	)

	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sites = []store.Site{
		{ID: 1, ConfigID: 1, SiteKey: "a", Name: "包甲", Kind: string(config.KindCSP), Jar: refA, Enabled: true},
		{ID: 2, ConfigID: 1, SiteKey: "b", Name: "包乙", Kind: string(config.KindCSP), Jar: refB, Enabled: true},
	}

	var uiCtx *ui.Context
	tt := ui.NewTester(func() {
		uiCtx = ui.Current()
		s.view()
	}, 390, 844)
	// Start preparing Package A, then switch to Package B before A finishes.
	s.startJarPrepare(uiCtx, 1, s.settings.sites[0], false)
	s.refresh()
	tt.Frame()
	ctxA := <-startedA
	s.startJarPrepare(uiCtx, 1, s.settings.sites[1], false)
	s.refresh()
	tt.Frame()
	if ctxA.Err() != context.Canceled {
		t.Fatal("switching to another JAR must cancel the previous prepare")
	}
	// Release Package A late with a valid digest; it must not hijack Package B.
	close(releaseA)
	<-doneA
	waitUI(t, tt, func() bool {
		return s.settings.jarAuth != nil && s.settings.jarAuth.ref == refB && s.settings.jarAuth.digest == digestB
	})
	tt.Frame()
	if err := tt.Click("同意并信任"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return s.settings.jarAuth == nil && s.settings.jarTrusted[refB] })
	if len(trustCalls) != 1 || trustCalls[0] != refB+"|"+digestB || s.settings.jarTrusted[refA] {
		t.Fatalf("misauthorized package: trustCalls=%+v trusted=%+v", trustCalls, s.settings.jarTrusted)
	}

	// Pressing back while preparing must cancel and close without allowing stale finish.
	releaseA2 := make(chan struct{})
	doneA2 := make(chan struct{}, 1)
	jarPrepareCall = func(_ *app.Service, ctx context.Context, r string) (string, error) {
		startedA <- ctx
		<-releaseA2
		doneA2 <- struct{}{}
		return digestA, nil
	}
	s.startJarPrepare(uiCtx, 1, s.settings.sites[0], false)
	s.refresh()
	tt.Frame()
	ctxA2 := <-startedA
	s.goBack()
	s.refresh()
	tt.Frame()
	if ctxA2.Err() != context.Canceled || s.settings.sheet != setSheetNone || s.settings.jarAuth != nil {
		t.Fatal("goBack did not cancel active JAR prepare and close sources sheet")
	}
	close(releaseA2)
	<-doneA2
	tt.Frame()
	if s.settings.jarAuth != nil {
		t.Fatal("late prepare revived auth state after back")
	}

	// Collapsing sites while preparing must also cancel and ignore late callback.
	s.settings.sheet = setSheetSources
	releaseA3 := make(chan struct{})
	doneA3 := make(chan struct{}, 1)
	jarPrepareCall = func(_ *app.Service, ctx context.Context, _ string) (string, error) {
		startedA <- ctx
		<-releaseA3
		doneA3 <- struct{}{}
		return digestA, nil
	}
	s.startJarPrepare(uiCtx, 1, s.settings.sites[0], false)
	s.refresh()
	tt.Frame()
	ctxA3 := <-startedA
	s.toggleSitesWithCtx(uiCtx, 1)
	s.refresh()
	tt.Frame()
	if ctxA3.Err() != context.Canceled || s.settings.sitesFor != 0 || s.settings.jarAuth != nil {
		t.Fatal("collapsing sites did not cancel active JAR prepare")
	}
	close(releaseA3)
	<-doneA3
	tt.Frame()
	if s.settings.jarAuth != nil {
		t.Fatal("late prepare revived auth state after collapsing sites")
	}
}

func TestAndroidJarUpdateCheckUnchangedAndChanged(t *testing.T) {
	const (
		ref       = "https://example.com/up.jar"
		oldDigest = "3333333333333333333333333333333333333333333333333333333333333333"
		newDigest = "4444444444444444444444444444444444444444444444444444444444444444"
	)
	var mu sync.Mutex
	isTrusted := true
	changed := false
	var trustCalls []string

	stubJarHooks(t, "android",
		func(*app.Service, string) bool {
			mu.Lock()
			defer mu.Unlock()
			return isTrusted
		},
		func(*app.Service, context.Context, string) (string, error) {
			mu.Lock()
			defer mu.Unlock()
			if !changed {
				return oldDigest, nil
			}
			isTrusted = false
			return newDigest, nil
		},
		func(_ *app.Service, r, d string) error {
			mu.Lock()
			defer mu.Unlock()
			trustCalls = append(trustCalls, r+"|"+d)
			isTrusted = true
			return nil
		},
	)

	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sites = []store.Site{
		{ID: 1, ConfigID: 1, SiteKey: "s1", Name: "主站", Kind: string(config.KindCSP), Jar: ref, Enabled: true},
		{ID: 2, ConfigID: 1, SiteKey: "s2", Name: "备站", Kind: string(config.KindCSP), Jar: ref, Enabled: true},
	}
	s.settings.jarTrusted = map[string]bool{ref: true}

	// 1. Unchanged update check: stays trusted, no re-confirm prompt.
	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return s.settings.jarAuth == nil && s.settings.notice != "" })
	if !tt.HasText("JAR 包内容未变化，无需重新授权") || !s.settings.jarTrusted[ref] || len(trustCalls) != 0 {
		t.Fatalf("unchanged check state wrong: notice=%q trusted=%v", s.settings.notice, s.settings.jarTrusted[ref])
	}

	// 2. Changed update check: drops to untrusted and asks for re-confirmation.
	mu.Lock()
	changed = true
	mu.Unlock()
	if err := tt.Click("检查更新"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool {
		return s.settings.jarAuth != nil && s.settings.jarAuth.digest == newDigest && !s.settings.jarTrusted[ref]
	})
	if !tt.HasText("JAR 包内容已更新，请重新确认信任") || !tt.HasText("44444444 44444444 44444444 44444444") {
		t.Fatal("changed update check must invalidate trust and show new digest")
	}

	// Cancel keeps untrusted.
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	if s.settings.jarTrusted[ref] || len(trustCalls) != 0 || !tt.HasText("未授权") {
		t.Fatal("cancelling updated JAR must leave it untrusted")
	}

	// Re-prepare and confirm trusts new digest and refreshes both sites.
	if err := tt.Click("授权"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return s.settings.jarAuth != nil && s.settings.jarAuth.digest == newDigest })
	if err := tt.Click("同意并信任"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool { return s.settings.jarAuth == nil && s.settings.jarTrusted[ref] })
	if len(trustCalls) != 1 || trustCalls[0] != ref+"|"+newDigest || !tt.HasText("已授权") {
		t.Fatalf("confirm updated JAR failed: trustCalls=%+v", trustCalls)
	}
}

func TestIOSJarSiteShowsUnsupportedWithoutActions(t *testing.T) {
	stubJarHooks(t, "ios",
		func(*app.Service, string) bool {
			t.Fatal("iOS must not call JarTrusted")
			return false
		},
		func(*app.Service, context.Context, string) (string, error) {
			t.Fatal("iOS must not call PrepareJar")
			return "", nil
		},
		func(*app.Service, string, string) error {
			t.Fatal("iOS must not call TrustJar")
			return nil
		},
	)
	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sites = []store.Site{
		{ID: 1, ConfigID: 1, SiteKey: "csp1", Name: "JAR站", Kind: string(config.KindCSP), Jar: "https://example.com/a.jar", Enabled: true},
		{ID: 2, ConfigID: 1, SiteKey: "cms1", Name: "CMS站", Kind: string(config.KindJSON), Enabled: true},
	}
	tt := ui.NewTester(func() {
		s.changed = ui.NewSignal(struct{}{})
		ui.Dynamic(func() {
			s.changed.Get()
			s.sourcesSheet()
		})
	}, 390, 844)
	if !tt.HasText("JAR站") || !tt.HasText("iOS 不支持 JAR 源") || !tt.HasText("CMS站") {
		t.Fatal("iOS must keep JAR site visible with explicit unsupported wording")
	}
	for _, forbidden := range []string{"授权", "检查更新", "同意并信任", "准备中…"} {
		if tt.HasText(forbidden) {
			t.Fatalf("iOS must not render JAR action %q", forbidden)
		}
	}
}

func TestSearchUntrustedJarShowsSettingsReminder(t *testing.T) {
	s := fakeShell()
	s.search.open = true
	s.search.searching = true
	s.search.searchDone = true
	s.search.total = 2
	s.search.groups = []searchGroup{
		searchGroupOf(library.SiteResult{
			Entry:   library.Entry{Site: config.Site{Name: "甲JAR", Key: "a", Kind: config.KindCSP}},
			Failure: &library.Failure{Class: library.ClassAuth, Err: jarspider.ErrUntrusted},
		}),
		searchGroupOf(library.SiteResult{
			Entry:   library.Entry{Site: config.Site{Name: "乙源", Key: "b", Kind: config.KindJSON}},
			Failure: &library.Failure{Class: library.ClassNetwork, Err: errors.New("raw-internal-error")},
		}),
	}
	tt := ui.NewTester(s.view, 390, 844)
	if !tt.HasText("有 JAR 源尚未授权，请到「设置 → 影视源」确认信任") {
		t.Fatal("aggregated search view missing untrusted JAR settings reminder")
	}
	if tt.HasText("raw-internal-error") {
		t.Fatal("search view leaked raw error")
	}
	if err := tt.Click("按源分组"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText(jarUntrustedText) || !tt.HasText(failureClassTexts[library.ClassNetwork]) || tt.HasText("raw-internal-error") {
		t.Fatal("per-source search view missing friendly failure messages")
	}
}

func TestAndroidJarNarrowLayoutBounds(t *testing.T) {
	const (
		ref    = "https://very-long-subdomain.example.com/path/custom_tvbox_spider_bundle.jar"
		digest = "abcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789"
	)
	stubJarHooks(t, "android",
		func(*app.Service, string) bool { return false },
		nil, nil,
	)
	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sites = []store.Site{
		{ID: 1, ConfigID: 1, SiteKey: "long", Name: "一个非常非常长的JAR站点名称测试截断", Kind: string(config.KindCSP), Jar: ref, Enabled: true},
	}
	s.settings.jarAuth = &jarAuthState{
		configID: 1, siteID: 1, siteKey: "long", ref: ref, digest: digest,
	}
	tt := ui.NewTester(s.view, 320, 640)
	tt.SetInsets(44, 0, 34, 0)
	for _, label := range []string{"JAR", "授权", "同意并信任", "取消"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("missing label %q on narrow layout", label)
		}
		if r.X < 0 || r.X+r.W > 320 || r.Y < 0 || r.Y+r.H > 640 {
			t.Fatalf("label %q out of bounds on 320x640: %+v", label, r)
		}
	}
}

type fakeProxySpider struct {
	closed atomic.Int32
}

func (f *fakeProxySpider) Proxy(context.Context, map[string]string, map[string]string) (proxy.SpiderResponse, error) {
	return proxy.SpiderResponse{Status: 200, Mime: "application/octet-stream", Body: []byte("ok")}, nil
}

func (f *fakeProxySpider) Close() { f.closed.Add(1) }

func openTestJarPlayback(t *testing.T, svc *playback.Service) (*playback.Opened, *fakeProxySpider) {
	t.Helper()
	sp := &fakeProxySpider{}
	opened, err := svc.Open(t.Context(), catalog.Playback{
		URL:    "proxy://do=test",
		Jar:    true,
		Spider: sp,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return opened, sp
}

type testSystemEngine struct {
	*testVideoEngine
}

func (*testSystemEngine) isSystemVideo() bool { return true }

func TestJarReimportReloadsSitesAndInvalidatesOldAuth(t *testing.T) {
	st, err := store.OpenWithSecrets(filepath.Join(t.TempDir(), "test.db"), secrets.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	const (
		cfgURL = "https://example.com/cfg.json"
		refOld = "https://example.com/old.jar"
		refNew = "https://example.com/new.jar"
	)
	cfgID, err := st.ImportConfig(store.Config{Name: "旧配置", URL: cfgURL, Enabled: true}, []store.Site{
		{SiteKey: "a", Name: "甲站", Kind: string(config.KindCSP), API: "csp_A", Jar: refOld, Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	stubJarHooks(t, "android",
		func(_ *app.Service, ref string) bool { return ref == refNew },
		nil, nil,
	)

	s := fakeShell()
	s.svc = app.NewService(&app.App{Store: st, Dir: t.TempDir()})
	s.serversRead = true
	s.tab = tabSettings
	s.settings.sheet = setSheetImport
	s.settings.sitesFor = cfgID
	s.settings.sitesSeq = 1
	s.settings.sites = []store.Site{{ID: 1, ConfigID: cfgID, SiteKey: "a", Name: "甲站", Kind: string(config.KindCSP), Jar: refOld, Enabled: true}}
	s.settings.jarTrusted = map[string]bool{refOld: false}
	oldCtx, oldCancel := context.WithCancel(context.Background())
	oldAuth := &jarAuthState{configID: cfgID, sitesSeq: 1, siteID: 1, ref: refOld, digest: "aaaa", ctx: oldCtx, cancel: oldCancel}
	s.settings.jarAuth = oldAuth

	// Re-import updates the stored config's JAR to refNew.
	if _, err := st.ImportConfig(store.Config{Name: "新配置", URL: cfgURL, Enabled: true}, []store.Site{
		{SiteKey: "a", Name: "甲站", Kind: string(config.KindCSP), API: "csp_A", Jar: refNew, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}

	var uiCtx *ui.Context
	tt := ui.NewTester(func() {
		uiCtx = ui.Current()
		s.view()
	}, 390, 844)
	s.finishImport(uiCtx, nil)
	if oldCtx.Err() != context.Canceled || s.settings.jarAuth != nil {
		t.Fatal("re-import must cancel active JAR auth")
	}
	waitUI(t, tt, func() bool {
		return !s.settings.sitesLoading && len(s.settings.sites) == 1 && s.settings.sites[0].Jar == refNew
	})
	if !s.settings.jarTrusted[refNew] || s.settings.jarTrusted[refOld] {
		t.Fatalf("jarTrusted not refreshed for re-imported config: %+v", s.settings.jarTrusted)
	}
	// Late callback from old snapshot must not touch new snapshot.
	s.finishJarPrepare(uiCtx, oldAuth, oldCtx, "aaaa", false, nil)
	if s.settings.jarAuth != nil || !s.settings.jarTrusted[refNew] {
		t.Fatal("late callback from pre-reimport snapshot corrupted new state")
	}

	// Partial multi-depot import failure: keep error notice, still cancel old auth and reload sites.
	const refPartial = "https://example.com/partial.jar"
	if _, err := st.ImportConfig(store.Config{Name: "部分更新", URL: cfgURL, Enabled: true}, []store.Site{
		{SiteKey: "a", Name: "甲站", Kind: string(config.KindCSP), API: "csp_A", Jar: refPartial, Enabled: true},
	}); err != nil {
		t.Fatal(err)
	}
	s.settings.sheet = setSheetImport
	failCtx, failCancel := context.WithCancel(context.Background())
	s.settings.jarAuth = &jarAuthState{configID: cfgID, sitesSeq: s.settings.sitesSeq, siteID: 1, ref: refNew, ctx: failCtx, cancel: failCancel}
	s.finishImport(uiCtx, errors.New("partial fail"))
	if failCtx.Err() != context.Canceled || s.settings.jarAuth != nil || s.settings.sheet != setSheetImport || !strings.Contains(s.settings.notice, "partial fail") {
		t.Fatalf("failed import state wrong: sheet=%d notice=%q auth=%v", s.settings.sheet, s.settings.notice, s.settings.jarAuth)
	}
	waitUI(t, tt, func() bool {
		return !s.settings.sitesLoading && len(s.settings.sites) == 1 && s.settings.sites[0].Jar == refPartial
	})
}

func TestSiteSwitchSerializesWritesAndRevertsOnError(t *testing.T) {
	prevWrite := setSiteEnabledCall
	t.Cleanup(func() { setSiteEnabledCall = prevWrite })

	release := make(chan error, 2)
	var writes atomic.Int32
	setSiteEnabledCall = func(_ *app.Service, _ int64, _ bool) error {
		writes.Add(1)
		return <-release
	}

	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 1
	s.settings.sitesSeq = 1
	s.settings.sites = []store.Site{
		{ID: 7, ConfigID: 1, SiteKey: "s1", Name: "站点一", Kind: string(config.KindCSP), Jar: "https://example.com/a.jar", Enabled: true},
	}

	var uiCtx *ui.Context
	tt := ui.NewTester(func() {
		uiCtx = ui.Current()
		s.view()
	}, 390, 844)

	// Rapid double toggle must only issue one in-flight write.
	s.toggleSiteEnabled(uiCtx, 1, 7)
	s.toggleSiteEnabled(uiCtx, 1, 7)
	if s.settings.sites[0].Enabled || !s.settings.siteWriting[7] {
		t.Fatal("first toggle should optimistically flip and lock site")
	}
	release <- errors.New("db write failed")
	waitUI(t, tt, func() bool { return !s.settings.siteWriting[7] })
	if writes.Load() != 1 || !s.settings.sites[0].Enabled || s.settings.notice == "" {
		t.Fatalf("failed write must serialize, revert and notify: writes=%d enabled=%v notice=%q",
			writes.Load(), s.settings.sites[0].Enabled, s.settings.notice)
	}

	// Reload while a write is in flight: late error must not revert the new snapshot.
	s.settings.notice = ""
	s.toggleSiteEnabled(uiCtx, 1, 7)
	s.settings.sitesSeq++
	s.settings.sites = []store.Site{{ID: 7, ConfigID: 1, SiteKey: "s1", Name: "站点一", Enabled: false}}
	release <- errors.New("stale write failed")
	waitUI(t, tt, func() bool { return !s.settings.siteWriting[7] })
	if s.settings.sites[0].Enabled {
		t.Fatal("stale write error reverted a reloaded snapshot")
	}

	// Cross-version collapse & re-expand with real store: write completion reconciles stale or still-loading view with DB.
	st, err := store.OpenWithSecrets(filepath.Join(t.TempDir(), "toggle.db"), secrets.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfgID, err := st.ImportConfig(store.Config{Name: "配置", URL: "https://example.com/t.json", Enabled: true}, []store.Site{
		{SiteKey: "s1", Name: "站点一", Kind: string(config.KindJSON), API: "https://example.com/api", Enabled: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	sites, err := st.ListSites(cfgID, true)
	if err != nil || len(sites) != 1 {
		t.Fatal("missing fixture site")
	}
	siteID := sites[0].ID
	s.svc = app.NewService(&app.App{Store: st, Dir: t.TempDir()})
	s.settings.sitesFor = cfgID
	s.settings.sitesSeq = 10
	s.settings.sites = sites
	setSiteEnabledCall = func(svc *app.Service, id int64, enabled bool) error {
		if err := <-release; err != nil {
			return err
		}
		return svc.SetSiteEnabled(id, enabled)
	}

	// Start turning off, then collapse & re-expand BEFORE write commits (stale read sees Enabled=true).
	s.toggleSiteEnabled(uiCtx, cfgID, siteID)
	s.toggleSitesWithCtx(uiCtx, cfgID) // collapse
	s.toggleSitesWithCtx(uiCtx, cfgID) // re-expand -> reads pre-write Enabled=true
	waitUI(t, tt, func() bool { return !s.settings.sitesLoading && len(s.settings.sites) == 1 })
	if !s.settings.sites[0].Enabled {
		t.Fatal("expected stale pre-write read to show Enabled=true")
	}
	release <- nil // write now commits Enabled=false to SQLite
	waitUI(t, tt, func() bool {
		return !s.settings.siteWriting[siteID] && !s.settings.sitesLoading && len(s.settings.sites) == 1 && !s.settings.sites[0].Enabled
	})

	// Start turning back on while a reload is still marked loading; write failure reconciles to DB (false) and notifies.
	s.settings.notice = ""
	s.toggleSiteEnabled(uiCtx, cfgID, siteID)
	s.settings.sitesSeq++
	s.settings.sitesLoading = true
	release <- errors.New("write failed")
	waitUI(t, tt, func() bool {
		return !s.settings.siteWriting[siteID] && !s.settings.sitesLoading && len(s.settings.sites) == 1 && !s.settings.sites[0].Enabled
	})
	if s.settings.notice == "" {
		t.Fatal("cross-version write failure lost user notice")
	}
}

func TestStaleJarCallbackDoesNotOverwriteTrustAndRefreshesCacheChange(t *testing.T) {
	const (
		refA = "https://example.com/a.jar"
		refB = "https://example.com/b.jar"
	)
	var mu sync.Mutex
	disk := map[string]bool{refA: false, refB: false}
	gateOldRefresh := make(chan struct{})
	blockOldRefresh := false
	oldRefreshStarted := make(chan struct{}, 1)
	trustAStarted := make(chan struct{}, 1)
	releaseTrustA := make(chan struct{})
	prepareBStarted := make(chan struct{}, 1)
	releasePrepareB := make(chan struct{})

	stubJarHooks(t, "android",
		func(_ *app.Service, r string) bool {
			mu.Lock()
			block := blockOldRefresh && r == refA
			val := disk[r]
			mu.Unlock()
			if block {
				oldRefreshStarted <- struct{}{}
				<-gateOldRefresh
				return false // stale read captured before newer confirmation
			}
			return val
		},
		func(_ *app.Service, _ context.Context, r string) (string, error) {
			if r == refB {
				prepareBStarted <- struct{}{}
				<-releasePrepareB
				return "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", nil
			}
			return "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
		},
		func(_ *app.Service, r, _ string) error {
			if r == refA {
				trustAStarted <- struct{}{}
				<-releaseTrustA
				mu.Lock()
				disk[refA] = true
				mu.Unlock()
			}
			return nil
		},
	)

	s := fakeShell()
	s.tab = tabSettings
	s.settings.sheet = setSheetSources
	s.settings.sitesFor = 2
	s.settings.sitesSeq = 5
	s.settings.sites = []store.Site{
		{ID: 1, ConfigID: 2, SiteKey: "a", Name: "包甲", Kind: string(config.KindCSP), Jar: refA, Enabled: true},
		{ID: 2, ConfigID: 2, SiteKey: "b", Name: "包乙", Kind: string(config.KindCSP), Jar: refB, Enabled: true},
	}
	s.settings.jarTrusted = map[string]bool{refA: false, refB: false}

	var uiCtx *ui.Context
	tt := ui.NewTester(func() {
		uiCtx = ui.Current()
		s.view()
	}, 390, 844)

	// 1. Reverse-order concurrency: confirm A, collapse/reopen, start preparing B,
	// A finishes confirming (triggers refresh -> A=true), then B finishes preparing;
	// B must NOT overwrite A back to false.
	authA := &jarAuthState{configID: 2, sitesSeq: 5, siteID: 1, ref: refA, digest: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	s.settings.jarAuth = authA
	s.confirmJarTrust(uiCtx)
	<-trustAStarted
	// Simulate collapse + reopen (new sitesSeq) while A's TrustJar is still running, then start preparing B.
	s.cancelJarAuth()
	s.settings.sitesSeq++
	s.startJarPrepare(uiCtx, 2, s.settings.sites[1], false)
	<-prepareBStarted
	// A commits on disk and refreshes UI to A=true first.
	close(releaseTrustA)
	waitUI(t, tt, func() bool { return s.settings.jarTrusted[refA] })
	// Now B's prepare completes; authoritative refresh must keep A=true and show B's digest.
	close(releasePrepareB)
	waitUI(t, tt, func() bool {
		return s.settings.jarAuth != nil && s.settings.jarAuth.ref == refB && s.settings.jarAuth.digest != ""
	})
	tt.Frame()
	if !s.settings.jarTrusted[refA] || s.settings.jarTrusted[refB] {
		t.Fatalf("prepare B overwrote concurrent trust A: %+v", s.settings.jarTrusted)
	}

	// 2. Cancelled cross-version prepare returning context.Canceled AFTER disk changed must still refresh current view.
	mu.Lock()
	disk[refA] = false
	mu.Unlock()
	oldCtx := t.Context()
	staleAuth := &jarAuthState{configID: 1, sitesSeq: 2, siteID: 9, ref: refA, ctx: oldCtx}
	s.finishJarPrepare(uiCtx, staleAuth, oldCtx, "", false, context.Canceled)
	waitUI(t, tt, func() bool { return !s.settings.jarTrusted[refA] })

	// 3. Old background refresh finishing AFTER a newer TrustJar confirmation must NOT overwrite trusted=true.
	mu.Lock()
	blockOldRefresh = true
	mu.Unlock()
	s.refreshCurrentJarTrust(uiCtx)
	<-oldRefreshStarted
	mu.Lock()
	blockOldRefresh = false
	disk[refA] = true
	mu.Unlock()
	newAuth := &jarAuthState{configID: 2, sitesSeq: s.settings.sitesSeq, siteID: 1, ref: refA, digest: "abcd", trusting: true}
	s.settings.jarAuth = newAuth
	s.finishJarTrust(uiCtx, newAuth, nil)
	waitUI(t, tt, func() bool { return s.settings.jarTrusted[refA] && s.settings.jarAuth == nil })
	close(gateOldRefresh)
	time.Sleep(15 * time.Millisecond)
	tt.Frame()
	if !s.settings.jarTrusted[refA] {
		t.Fatal("old refresh overwrote newer confirmation")
	}
}

func TestPlayerStartupFailureClosesOpenedAndKeepsSystemFallbackSession(t *testing.T) {
	prevOpen, prevFallback := openPlayerVideo, openFallbackVideo
	t.Cleanup(func() {
		openPlayerVideo = prevOpen
		openFallbackVideo = prevFallback
	})

	pb := playback.New(nil, "")
	t.Cleanup(func() { _ = pb.Close() })

	// 1. Immediate startup failure (win == nil): must close opened and release JAR spider.
	{
		opened, sp := openTestJarPlayback(t, pb)
		p := &playerState{}
		s := &shell{player: p}
		if s.applyOpenedEpisode(p, opened, 0) {
			t.Fatal("nil window must fail startup")
		}
		if p.opened != nil || p.openErr == "" || sp.closed.Load() != 1 {
			t.Fatalf("nil window leaked opened: opened=%v err=%q closed=%d", p.opened, p.openErr, sp.closed.Load())
		}
	}

	// 2. Immediate startup failure (openVideo returns error): must close opened and release JAR spider.
	{
		openPlayerVideo = func(*mygo.Window, string, bool, bool) (videoEngine, error) {
			return nil, errors.ErrUnsupported
		}
		opened, sp := openTestJarPlayback(t, pb)
		p := &playerState{}
		s := &shell{win: &mygo.Window{}, player: p}
		if s.applyOpenedEpisode(p, opened, 0) {
			t.Fatal("openVideo failure must fail startup")
		}
		if p.opened != nil || p.openErr == "" || sp.closed.Load() != 1 {
			t.Fatalf("openVideo failure leaked opened: opened=%v err=%q closed=%d", p.opened, p.openErr, sp.closed.Load())
		}
	}

	// 3. Immediate startup failure (background separate-layer PiP resigned): must close opened.
	{
		opened, sp := openTestJarPlayback(t, pb)
		p := &playerState{}
		s := &shell{win: &mygo.Window{}, player: p, pip: pictureInPicture{separateLayer: true, resigned: true}}
		if s.applyOpenedEpisode(p, opened, 0) {
			t.Fatal("resigned separate layer must fail startup")
		}
		if p.opened != nil || p.openErr == "" || sp.closed.Load() != 1 {
			t.Fatalf("resigned PiP leaked opened: opened=%v err=%q closed=%d", p.opened, p.openErr, sp.closed.Load())
		}
	}

	// 4. Primary engine fails before Ready, system fallback SUCCEEDS (keeping opened alive),
	// then fallback system engine fails asynchronously before Ready (releasing engine and opened).
	{
		primary := &testVideoEngine{}
		fallback := &testSystemEngine{testVideoEngine: &testVideoEngine{}}
		openPlayerVideo = func(*mygo.Window, string, bool, bool) (videoEngine, error) {
			return primary, nil
		}
		var fallbackCalls int
		var fallbackURL string
		var closedBeforeFallback int32
		opened, sp := openTestJarPlayback(t, pb)
		openFallbackVideo = func(_ *mygo.Window, url string, _ bool) (videoEngine, error) {
			fallbackCalls++
			fallbackURL = url
			closedBeforeFallback = sp.closed.Load()
			return fallback, nil
		}
		p := &playerState{releaseAwake: func() {}}
		s := &shell{win: &mygo.Window{}, player: p}
		if !s.applyOpenedEpisode(p, opened, 0) {
			t.Fatal("primary startup should succeed")
		}
		if p.opened != opened || sp.closed.Load() != 0 {
			t.Fatal("opened closed prematurely after primary start")
		}
		primary.notify(videoplayer.State{Error: "demuxer error"})
		if !primary.closed || p.player != fallback || p.opened != opened ||
			fallbackURL != opened.URL || closedBeforeFallback != 0 || sp.closed.Load() != 0 {
			t.Fatalf("fallback lost session: primaryClosed=%v player=%v opened=%v closedBefore=%d closedNow=%d",
				primary.closed, p.player == fallback, p.opened == opened, closedBeforeFallback, sp.closed.Load())
		}
		// Fallback system player errors asynchronously before Ready: must destroy engine and close opened, no 2nd fallback.
		fallback.notify(videoplayer.State{Error: "system player failed"})
		if !fallback.closed || p.player != nil || p.opened != nil || p.vp.Error == "" || sp.closed.Load() != 1 || fallbackCalls != 1 {
			t.Fatalf("system fallback async error leaked resources: closed=%v player=%v opened=%v sp=%d calls=%d",
				fallback.closed, p.player, p.opened, sp.closed.Load(), fallbackCalls)
		}
	}

	// 5. Direct system player created successfully, then errors asynchronously before Ready:
	// must destroy engine and close opened immediately.
	{
		sys := &testSystemEngine{testVideoEngine: &testVideoEngine{}}
		openPlayerVideo = func(*mygo.Window, string, bool, bool) (videoEngine, error) {
			return sys, nil
		}
		opened, sp := openTestJarPlayback(t, pb)
		p := &playerState{releaseAwake: func() {}}
		s := &shell{win: &mygo.Window{}, player: p}
		if !s.applyOpenedEpisode(p, opened, 0) {
			t.Fatal("system startup should succeed")
		}
		sys.notify(videoplayer.State{Error: "media error"})
		if !sys.closed || p.player != nil || p.opened != nil || p.vp.Error == "" || sp.closed.Load() != 1 {
			t.Fatalf("direct system async error leaked resources: closed=%v player=%v opened=%v sp=%d",
				sys.closed, p.player, p.opened, sp.closed.Load())
		}
	}

	// 6. Primary engine fails before Ready and system fallback ALSO FAILS:
	// opened MUST be closed immediately since no engine remains.
	{
		primary := &testVideoEngine{}
		openPlayerVideo = func(*mygo.Window, string, bool, bool) (videoEngine, error) {
			return primary, nil
		}
		openFallbackVideo = func(*mygo.Window, string, bool) (videoEngine, error) {
			return nil, errors.New("system player failed")
		}
		opened, sp := openTestJarPlayback(t, pb)
		p := &playerState{releaseAwake: func() {}}
		s := &shell{win: &mygo.Window{}, player: p}
		if !s.applyOpenedEpisode(p, opened, 0) {
			t.Fatal("primary startup should succeed")
		}
		primary.notify(videoplayer.State{Error: "demuxer error"})
		if !primary.closed || p.player != nil || p.opened != nil || p.vp.Error == "" || sp.closed.Load() != 1 {
			t.Fatalf("failed fallback leaked opened: primaryClosed=%v player=%v opened=%v err=%q closed=%d",
				primary.closed, p.player, p.opened, p.vp.Error, sp.closed.Load())
		}
	}
}
