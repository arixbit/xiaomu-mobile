package main

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/arixbit/xiaomu-mobile/internal/app"
	"github.com/arixbit/xiaomu-mobile/internal/pan"
	"github.com/arixbit/xiaomu-mobile/internal/secrets"
)

func waitForDriveWrite(t *testing.T, s *shell, tt *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for s.settings.panWrite != nil && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
		tt.Frame()
	}
	if s.settings.panWrite != nil {
		t.Fatal("credential write did not complete")
	}
}

func TestManualDriveAuthorization(t *testing.T) {
	t.Cleanup(func() { pan.SetDefaultCredentials(pan.Credentials{}) })
	for _, tc := range []struct {
		provider   pan.Provider
		key, value string
	}{
		{pan.ProviderQuark, "pan.quark.cookie", "session=example"},
		{pan.ProviderUC, "pan.uc.cookie", "session=example; flag=1"},
		{pan.ProviderAli, "pan.ali.refresh_token", "example-refresh-token"},
		{pan.ProviderBaidu, "pan.baidu.cookie", "session=example"},
	} {
		t.Run(string(tc.provider), func(t *testing.T) {
			st := secrets.NewMemory()
			s := fakeShell()
			s.svc = app.NewService(&app.App{Secrets: st})
			s.serversRead, s.settings.panOpen, s.tab = true, true, tabSettings
			s.settings.pan = []app.PanProviderState{{Provider: tc.provider, Label: tc.provider.Label()}}
			tt := ui.NewTester(s.view, 390, 844)
			if err := tt.Click("添加授权"); err != nil {
				t.Fatal(err)
			}
			tt.SetClipboard(tc.value)
			if err := tt.Click("从剪贴板粘贴"); err != nil {
				t.Fatal(err)
			}
			if err := tt.Click("保存授权"); err != nil {
				t.Fatal(err)
			}
			waitForDriveWrite(t, s, tt)
			if !tt.HasText("已添加授权") || s.settings.sheet != setSheetNone || s.settings.panCredential != "" {
				t.Fatal("save did not clear the form and refresh the drive list")
			}
			if got, ok, err := st.Get(tc.key); err != nil || !ok || got != tc.value {
				t.Fatal("credential missing under provider key")
			}
			if err := tt.Click("移除授权"); err != nil {
				t.Fatal(err)
			}
			waitForDriveWrite(t, s, tt)
			if _, found, err := st.Get(tc.key); err != nil || found {
				t.Fatal("removed credential still present")
			}
		})
	}
}

func TestDriveAuthorizationReturnCancelAndFailure(t *testing.T) {
	s := fakeShell()
	s.svc = app.NewService(&app.App{Secrets: secrets.Unavailable{}})
	s.settings.pan = s.svc.PanProviders()
	s.settings.panOpen, s.settings.sheet = true, setSheetPanLogin
	var opened string
	var openErr error
	tt := ui.NewTester(func(c *ui.Context) {
		s.finishPanWrite()
		s.panLoginSheet(c, func(url string) error {
			opened = url
			return openErr
		})
	}, 390, 844)
	for _, err := range []error{errors.New("no browser"), nil} {
		openErr = err
		if err := tt.Click("打开官方登录页"); err != nil {
			t.Fatal(err)
		}
		if opened != pan.ProviderQuark.LoginURL() || s.settings.sheet != setSheetPanLogin ||
			tt.HasText("无法打开登录页，请稍后重试") != (openErr != nil) {
			t.Fatal("browser handoff lost the form or the browser error")
		}
	}
	if err := tt.Click("保存授权"); err != nil || !tt.HasText("请先填写授权凭证") {
		t.Fatal("missing empty-input feedback")
	}
	if err := tt.Click("授权凭证"); err != nil {
		t.Fatal(err)
	}
	tt.Type("example=only")
	if err := tt.Click("保存授权"); err != nil {
		t.Fatal(err)
	}
	waitForDriveWrite(t, s, tt)
	if !tt.HasText("无法保存授权，请稍后重试") || s.settings.pan[0].LoggedIn {
		t.Fatal("failed save appeared successful")
	}
	s.goBack()
	if s.settings.sheet != setSheetNone || !s.settings.panOpen || s.settings.panCredential != "" || s.settings.panError != "" {
		t.Fatal("back did not discard the credential and return to the drive list")
	}
}

type waitingPanStore struct {
	*secrets.Memory
	release chan struct{}
	calls   int
}

func (st *waitingPanStore) Set(key, value string) error {
	<-st.release
	st.calls++
	return st.Memory.Set(key, value)
}

func TestDriveWriteWhileLeavingLoginSheet(t *testing.T) {
	t.Cleanup(func() { pan.SetDefaultCredentials(pan.Credentials{}) })
	st := &waitingPanStore{Memory: secrets.NewMemory(), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(st.release) })
	t.Cleanup(release)
	s := fakeShell()
	s.svc = app.NewService(&app.App{Secrets: st})
	s.serversRead, s.tab, s.settings.panOpen = true, tabSettings, true
	s.settings.pan = s.svc.PanProviders()
	s.settings.sheet, s.settings.panCredential = setSheetPanLogin, "session=example"
	tt := ui.NewTester(s.view, 390, 844)
	if err := tt.Click("保存授权"); err != nil || !tt.HasText("正在保存…") {
		t.Fatal("write did not return control to the form")
	}
	tt.Click("正在保存…")
	tt.Key(0, ui.KeyBack)
	if s.settings.panCredential != "" || s.settings.sheet != setSheetNone {
		t.Fatal("back retained a pending form")
	}
	tt.Click("添加授权")
	if s.settings.sheet != setSheetNone {
		t.Fatal("opened another form during a pending write")
	}
	release()
	waitForDriveWrite(t, s, tt)
	if st.calls != 1 || !tt.HasText("已添加授权") || s.settings.sheet != setSheetNone {
		t.Fatal("late result duplicated a write, reopened a sheet, or lost the authorization")
	}
}
