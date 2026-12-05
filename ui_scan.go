package main

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/ui"
)

// scanState is the QR import overlay (D12): camera preview full-screen,
// first code read fills the import field and starts the import.
type scanState struct {
	cam    *camera.Camera
	live   bool // true: live-source import field; false: config import field
	err    string
	done   bool
}

func (s *shell) openScan(live bool) {
	if s.win == nil {
		s.settings.notice = "扫码需要打开小幕窗口"
		return
	}
	st := &scanState{live: live}
	cam, err := camera.New(s.win, camera.Options{OnCode: func(code camera.Code) {
		text := strings.TrimSpace(code.Text)
		if text == "" {
			return
		}
		s.update(func() {
			if st.done {
				return
			}
			st.done = true
			if st.live {
				s.settings.importLiveURL = text
			} else {
				s.settings.importURL = text
			}
			s.closeScan()
			if st.live {
				s.startSettingsLiveImport()
			} else {
				s.startImport()
			}
		})
	}})
	if err != nil {
		if errors.Is(err, errors.ErrUnsupported) {
			s.settings.notice = "当前平台不支持扫码，先粘贴地址导入"
			return
		}
		st.err = "相机打不开：" + err.Error()
	}
	st.cam = cam
	s.scan = st
	s.update(func() {})
}

func (s *shell) closeScan() {
	if s.scan == nil {
		return
	}
	if s.scan.cam != nil {
		s.scan.cam.Destroy()
	}
	s.scan = nil
}

func (s *shell) scanView(c *ui.Context) {
	st := s.scan
	ui.Column(c).Fill().Children(func() {
		top, _, _, _ := c.SafeArea()
		ui.Row(c).FillWidth().Padding(10+top, 16, 6, 16).Gap(10).AlignItems(ui.Center).Shrink(0).Children(func() {
			if ui.Text(c, "‹ 返回").FontSize(16).TextColor(colText).Clicked() {
				s.closeScan()
			}
			ui.Text(c, "扫码导入").FontSize(16).FontWeight(600).TextColor(colText)
		})
		if st.err != "" {
			ui.Text(c, st.err).FontSize(14).TextColor(colMuted).Padding(16, 16)
			return
		}
		if st.cam != nil {
			ui.WebView(c, st.cam).Fill()
		}
		ui.Text(c, "把配置地址的二维码对准取景框").FontSize(13).TextColor(colMuted).Padding(10, 16)
	})
}
