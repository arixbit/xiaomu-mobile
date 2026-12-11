package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// maxUpdateBytes is a ceiling for one release APK, so a bad response
// cannot fill the phone.
const maxUpdateBytes int64 = 256 << 20

// ErrUpdateChecksum means the release checksum is unavailable, ambiguous,
// or does not match the downloaded APK.
var ErrUpdateChecksum = errors.New("update download: cannot verify APK checksum")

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

// DownloadUpdate verifies a release APK against its SHA256SUMS before
// saving it to dest. progress may be nil;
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
	// No Client.Timeout. A total cap would cut off a large APK that is
	// still transferring. ctx cancels the download; the size cap and
	// the host check stay in place.
	client = &http.Client{Transport: client.Transport, Jar: client.Jar, CheckRedirect: redirectPolicy(allow)}
	// GitHub browser_download_url points to releases/download/<tag>/<asset>.
	// Resolve the checksum alongside that asset before following any redirects.
	sums := u.JoinPath("..", "SHA256SUMS")
	sums.RawQuery, sums.Fragment = "", ""
	want, err := releaseChecksum(ctx, client, sums.String(), path.Base(u.Path))
	if err != nil {
		return err
	}
	resp, err := updateAsset(ctx, client, rawURL, "application/vnd.android.package-archive, application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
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
	hash := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, hash), src)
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
	if !bytes.Equal(hash.Sum(nil), want) {
		return ErrUpdateChecksum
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

func updateAsset(ctx context.Context, client *http.Client, rawURL, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("update download: refused url")
	}
	req.Header.Set("User-Agent", "xiaomu-mobile/"+Version)
	req.Header.Set("Accept", accept)
	resp, err := client.Do(req)
	if err != nil {
		return nil, downloadError(err)
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("update download: HTTP %d", resp.StatusCode)
	}
	return resp, nil
}

func releaseChecksum(ctx context.Context, client *http.Client, rawURL, name string) ([]byte, error) {
	resp, err := updateAsset(ctx, client, rawURL, "text/plain, application/octet-stream")
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUpdateChecksum, err)
	}
	defer resp.Body.Close()
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return nil, ErrUpdateChecksum
	}
	var sum []byte
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSuffix(line, "\r")
		if line == "" {
			continue
		}
		// sha256sum uses two spaces (text) or space and '*' (binary).
		// Lines that are not records for this APK (comments, other
		// files, broken rows) are ignored. A record for this APK with
		// a bad or repeated digest still fails the whole check.
		const width = sha256.Size * 2
		if len(line) <= width+2 || line[width] != ' ' || (line[width+1] != ' ' && line[width+1] != '*') || line[width+2:] != name {
			continue
		}
		decoded, decErr := hex.DecodeString(line[:width])
		if decErr != nil || sum != nil {
			return nil, ErrUpdateChecksum
		}
		sum = decoded
	}
	if sum == nil {
		return nil, ErrUpdateChecksum
	}
	return sum, nil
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
