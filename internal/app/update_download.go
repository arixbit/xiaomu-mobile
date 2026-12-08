package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// maxUpdateBytes is a ceiling for one release APK, so a bad response
// cannot fill the phone.
const maxUpdateBytes int64 = 256 << 20

// DirectAPK reports whether rawURL is an https APK on a GitHub release
// host. Other links stay in the browser.
func DirectAPK(rawURL string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme, "https") {
		return false
	}
	if !allowedUpdateHost(u.Hostname()) {
		return false
	}
	return strings.HasSuffix(strings.ToLower(u.EscapedPath()), ".apk")
}

func allowedUpdateHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	return host == "github.com" || host == "githubusercontent.com" || strings.HasSuffix(host, ".githubusercontent.com")
}

// DownloadUpdate saves a release APK to dest. progress may be nil;
// total is 0 when the server does not say how big the file is.
// Redirects may only stay on GitHub release hosts. Errors never
// include the request URL, which can carry a short-lived token.
func DownloadUpdate(ctx context.Context, rawURL, dest string, progress func(written, total int64)) error {
	return downloadUpdate(ctx, rawURL, dest, progress, nil, allowedUpdateHost, maxUpdateBytes)
}

func downloadUpdate(ctx context.Context, rawURL, dest string, progress func(written, total int64), client *http.Client, allow func(string) bool, maxBytes int64) error {
	if allow == nil {
		allow = allowedUpdateHost
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.User != nil || !strings.EqualFold(u.Scheme, "https") || !allow(u.Hostname()) || !strings.HasSuffix(strings.ToLower(u.EscapedPath()), ".apk") {
		return errors.New("update download: refused url")
	}
	if client == nil {
		client = &http.Client{}
	}
	client = &http.Client{Transport: client.Transport, Jar: client.Jar, CheckRedirect: redirectPolicy(allow)}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return errors.New("update download: refused url")
	}
	req.Header.Set("User-Agent", "xiaomu-mobile/"+Version)
	req.Header.Set("Accept", "application/vnd.android.package-archive, application/octet-stream")
	resp, err := client.Do(req)
	if err != nil {
		return downloadError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("update download: HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	f, err := os.OpenFile(part, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		f.Close()
		if !ok {
			os.Remove(part)
		}
	}()
	total := resp.ContentLength
	if total < 0 {
		total = 0
	}
	src := &progressReader{r: io.LimitReader(resp.Body, maxBytes+1), total: total, fn: progress}
	n, err := io.Copy(f, src)
	if err != nil {
		return downloadError(err)
	}
	if n > maxBytes {
		return errors.New("update download: file is too large")
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := apkMagic(part); err != nil {
		return err
	}
	if err := os.Rename(part, dest); err != nil {
		return err
	}
	ok = true
	if progress != nil {
		progress(n, total)
	}
	return nil
}

func redirectPolicy(allow func(string) bool) func(*http.Request, []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		if !strings.EqualFold(req.URL.Scheme, "https") || req.URL.User != nil || !allow(req.URL.Hostname()) {
			return errors.New("refused redirect")
		}
		return nil
	}
}

func downloadError(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return fmt.Errorf("update download: %s", ue.Err.Error())
	}
	return fmt.Errorf("update download: %s", err.Error())
}

func apkMagic(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var magic [4]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return errors.New("update download: not an apk")
	}
	if magic != [4]byte{'P', 'K', 0x03, 0x04} {
		return errors.New("update download: not an apk")
	}
	return nil
}

type progressReader struct {
	r     io.Reader
	n     int64
	total int64
	last  int64
	fn    func(written, total int64)
}

func (p *progressReader) Read(b []byte) (int, error) {
	n, err := p.r.Read(b)
	if n > 0 {
		p.n += int64(n)
		if p.fn != nil && (p.n-p.last >= 256<<10 || (p.total > 0 && p.n*100/p.total != p.last*100/p.total)) {
			p.last = p.n
			p.fn(p.n, p.total)
		}
	}
	return n, err
}
