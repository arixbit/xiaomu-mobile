package main

import (
	"context"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/config"
	"github.com/arixbit/xiaomu-mobile/internal/importer"
	"github.com/arixbit/xiaomu-mobile/internal/secrets"
	"github.com/arixbit/xiaomu-mobile/internal/store"
)

func newTestConfigShell(t *testing.T) (*shell, *store.Store) {
	t.Helper()
	st, err := store.OpenWithSecrets(filepath.Join(t.TempDir(), "test.db"), secrets.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	s := fakeShell()
	s.serversRead = true
	s.svc = app.NewService(&app.App{Store: st, Dir: t.TempDir()})
	s.tab = tabSettings
	s.settings.configs = nil
	s.settings.siteCounts = map[int64]int{}
	return s, st
}

func importTestConfig(t *testing.T, st *store.Store, name, rawURL string, current bool, sites ...store.Site) int64 {
	t.Helper()
	id, err := st.ImportConfig(store.Config{Name: name, URL: rawURL, Enabled: true}, sites)
	if err != nil {
		t.Fatal(err)
	}
	if current {
		if err := st.SetCurrentConfig(id); err != nil {
			t.Fatal(err)
		}
	}
	return id
}

func TestConfigSwitchSerializedAndDropsStaleReload(t *testing.T) {
	s, st := newTestConfigShell(t)
	idA := importTestConfig(t, st, "配置A", "https://example.com/a.json", true,
		store.Site{SiteKey: "a1", Name: "站A", Kind: string(config.KindJSON), API: "https://example.com/api/a", Enabled: true})
	idB := importTestConfig(t, st, "配置B", "https://example.com/b.json", false,
		store.Site{SiteKey: "b1", Name: "站B", Kind: string(config.KindJSON), API: "https://example.com/api/b", Enabled: true})
	s.settings.sheet = setSheetSources

	prevFetch := fetchConfigsWithCountsCall
	prevSwitch := switchConfigCall
	t.Cleanup(func() {
		fetchConfigsWithCountsCall = prevFetch
		switchConfigCall = prevSwitch
	})

	staleStarted := make(chan struct{})
	releaseStale := make(chan struct{})
	var fetchCalls atomic.Int32
	fetchConfigsWithCountsCall = func(sh *shell, inspect func(int64, []store.Site)) ([]store.Config, map[int64]int, error) {
		if fetchCalls.Add(1) == 1 {
			close(staleStarted)
			<-releaseStale
			return []store.Config{
				{ID: idA, Name: "配置A", URL: "https://example.com/a.json", IsCurrent: true},
				{ID: idB, Name: "配置B", URL: "https://example.com/b.json", IsCurrent: false},
			}, map[int64]int{idA: 1, idB: 1}, nil
		}
		return sh.fetchConfigsWithCounts(inspect)
	}

	firstSwitchStarted := make(chan struct{})
	releaseFirstSwitch := make(chan struct{})
	var (
		mu         sync.Mutex
		calls      []int64
		inFlight   int
		maxFlight  int
		switchStep atomic.Int32
	)
	switchConfigCall = func(svc *app.Service, id int64) error {
		mu.Lock()
		calls = append(calls, id)
		inFlight++
		if inFlight > maxFlight {
			maxFlight = inFlight
		}
		mu.Unlock()
		defer func() {
			mu.Lock()
			inFlight--
			mu.Unlock()
		}()
		if switchStep.Add(1) == 1 {
			close(firstSwitchStarted)
			<-releaseFirstSwitch
		}
		return svc.SwitchConfig(id)
	}

	s.search.searching = true
	s.search.searchDone = true
	s.search.submitted = "demo"
	s.search.groups = []searchGroup{{Site: "旧站"}}
	s.search.resultGroups = []searchGroup{{Site: "旧站"}}
	s.search.resultTitles = []titleGroup{{Title: "demo"}}
	s.search.resultGroupCount = 1
	s.search.total = 1
	s.search.searchCfgID = idA
	s.search.searchErr = "old"

	var uiCtx *ui.Context
	tt := ui.NewTester(func() {
		uiCtx = ui.Current()
		s.view()
	}, 390, 844)

	// Start a slow reload that will return stale A-current snapshot later.
	s.reloadConfigsWithCtx(uiCtx, nil)
	<-staleStarted

	// Rapidly click B -> A -> B; A should be coalesced away and B should settle strictly serially.
	s.switchConfigWithCtx(uiCtx, idB)
	<-firstSwitchStarted
	s.switchConfigWithCtx(uiCtx, idA)
	s.switchConfigWithCtx(uiCtx, idB)

	close(releaseFirstSwitch)
	waitUI(t, tt, func() bool {
		return !s.settings.switchingConfig && len(s.settings.configs) == 2 && s.settings.configs[1].IsCurrent
	})

	// Release the stale reload after B has already settled; configsSeq must drop it.
	close(releaseStale)
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	mu.Lock()
	gotCalls := append([]int64(nil), calls...)
	gotMaxFlight := maxFlight
	mu.Unlock()
	if gotMaxFlight != 1 {
		t.Fatalf("max concurrent SwitchConfig = %d, want 1", gotMaxFlight)
	}
	if !reflect.DeepEqual(gotCalls, []int64{idB, idB}) {
		t.Fatalf("SwitchConfig calls = %v, want [%d %d]", gotCalls, idB, idB)
	}
	current, err := st.CurrentConfig()
	if err != nil || current.ID != idB {
		t.Fatalf("store CurrentConfig = %+v, %v; want %d", current, err, idB)
	}
	if len(s.settings.configs) != 2 || s.settings.configs[0].IsCurrent || !s.settings.configs[1].IsCurrent {
		t.Fatalf("stale reload overwrote configs: %+v", s.settings.configs)
	}
	if !tt.HasText("example.com/a.json") || !tt.HasText("example.com/b.json") || !tt.HasText("已启用") || !tt.HasText("点击启用") {
		t.Fatalf("missing expected config row labels or URLs")
	}
	if s.search.searching || s.search.searchDone || s.search.submitted != "" || len(s.search.groups) != 0 ||
		len(s.search.resultGroups) != 0 || len(s.search.resultTitles) != 0 || s.search.total != 0 ||
		s.search.searchCfgID != 0 || s.search.searchErr != "" {
		t.Fatalf("search results were not reset on config switch: %+v", s.search)
	}
}

func TestOpeningSourcesSheetSyncsFromStoreAndReclickingCurrentReasserts(t *testing.T) {
	s, st := newTestConfigShell(t)
	idA := importTestConfig(t, st, "配置A", "https://example.com/a.json", true,
		store.Site{SiteKey: "a1", Name: "站A", Kind: string(config.KindJSON), API: "https://example.com/api/a", Enabled: true})
	idB := importTestConfig(t, st, "配置B", "https://example.com/b.json", false,
		store.Site{SiteKey: "b1", Name: "站B", Kind: string(config.KindJSON), API: "https://example.com/api/b", Enabled: true})

	// Seed stale UI state where B looks current even though SQLite has A current.
	s.settings.configs = []configRow{
		{ID: idA, Name: "配置A", Address: "example.com/a.json", IsCurrent: false},
		{ID: idB, Name: "配置B", Address: "example.com/b.json", IsCurrent: true},
	}
	s.settings.siteCounts = map[int64]int{idA: 1, idB: 1}

	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("影视源"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool {
		return len(s.settings.configs) == 2 && s.settings.configs[0].IsCurrent && !s.settings.configs[1].IsCurrent
	})

	// Seed stale UI state again and tap B directly even though UI marks B as current.
	s.settings.configs = []configRow{
		{ID: idA, Name: "配置A", Address: "example.com/a.json", IsCurrent: false},
		{ID: idB, Name: "配置B", Address: "example.com/b.json", IsCurrent: true},
	}
	s.refresh()
	tt.Frame()
	if err := tt.Click("配置B"); err != nil {
		t.Fatal(err)
	}
	waitUI(t, tt, func() bool {
		current, err := st.CurrentConfig()
		return err == nil && current.ID == idB && !s.settings.switchingConfig &&
			len(s.settings.configs) == 2 && !s.settings.configs[0].IsCurrent && s.settings.configs[1].IsCurrent
	})
	if !tt.HasText("1 个源 · 已启用") || !tt.HasText("1 个源 · 点击启用") {
		t.Fatalf("expected active and inactive config labels after reclick")
	}
}

func TestCloseImportCancelsInFlightURLImport(t *testing.T) {
	s, st := newTestConfigShell(t)
	idA := importTestConfig(t, st, "配置A", "https://example.com/a.json", true,
		store.Site{SiteKey: "a1", Name: "站A", Kind: string(config.KindJSON), API: "https://example.com/api/a", Enabled: true})
	s.settings.sheet = setSheetImport
	s.settings.importURL = "https://example.com/new.json"

	prevImport := importConfigCall
	t.Cleanup(func() { importConfigCall = prevImport })

	started := make(chan struct{})
	release := make(chan struct{})
	var importCtx atomic.Pointer[context.Context]
	importConfigCall = func(_ *app.Service, ctx context.Context, _ string, _ bool) ([]importer.Result, error) {
		importCtx.Store(&ctx)
		close(started)
		<-release
		// Simulate a late completion even after cancellation.
		return []importer.Result{{ConfigID: 99, Name: "晚到配置"}}, nil
	}

	var uiCtx *ui.Context
	tt := ui.NewTester(func() {
		uiCtx = ui.Current()
		s.view()
	}, 390, 844)

	s.startImportWithCtx(uiCtx)
	<-started
	if !s.settings.importing || s.settings.importCancel == nil {
		t.Fatal("expected import to be active")
	}

	s.closeImport()
	if s.settings.sheet != setSheetNone || s.settings.importing || s.settings.importCancel != nil {
		t.Fatalf("closeImport did not reset state: sheet=%d importing=%v cancel=%v", s.settings.sheet, s.settings.importing, s.settings.importCancel)
	}
	if ctx := *importCtx.Load(); ctx.Err() != context.Canceled {
		t.Fatalf("import ctx err = %v, want context.Canceled", ctx.Err())
	}

	close(release)
	time.Sleep(30 * time.Millisecond)
	tt.Frame()

	if s.settings.sheet != setSheetNone {
		t.Fatalf("late import callback reopened sheet: %d", s.settings.sheet)
	}
	current, err := st.CurrentConfig()
	if err != nil || current.ID != idA {
		t.Fatalf("store CurrentConfig = %+v, %v; want %d", current, err, idA)
	}
}

func TestFetchConfigsWithCountsExcludesMissingSites(t *testing.T) {
	s, st := newTestConfigShell(t)
	s1 := store.Site{SiteKey: "s1", Name: "保留站", Kind: string(config.KindJSON), API: "https://example.com/1", Enabled: true}
	s2 := store.Site{SiteKey: "s2", Name: "消失站", Kind: string(config.KindJSON), API: "https://example.com/2", Enabled: true}
	id := importTestConfig(t, st, "配置A", "https://example.com/a.json", true, s1, s2)
	if err := st.ReplaceSites(id, []store.Site{s1}); err != nil {
		t.Fatal(err)
	}

	var inspected int
	_, counts, err := s.fetchConfigsWithCounts(func(cfgID int64, sites []store.Site) {
		if cfgID == id {
			inspected = len(sites)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if counts[id] != 1 {
		t.Fatalf("active site count = %d, want 1", counts[id])
	}
	if inspected != 2 {
		t.Fatalf("inspect received %d sites, want 2 (including missing)", inspected)
	}
}
