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
	"strconv"
	"strings"
)

// maxUpdateBytes is a ceiling for one release APK, so a bad response
// cannot fill the phone.
const maxUpdateBytes int64 = 256 << 20

// ErrUpdateChecksum means the release checksum is unavailable, ambiguous,
// or does not match the downloaded APK.
var ErrUpdateChecksum = errors.New("update download: cannot verify APK checksum")

var errNotAPK = errors.New("update download: not an apk")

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
// saving it to dest. Bytes already stored for the same release URL are
// kept when the transfer fails or is cancelled, and the next call
// continues from that offset. The request always starts at rawURL;
// redirect targets are not stored. A response that ignores Range and
// returns 200 replaces the partial file. progress may be nil; total is
// 0 when the server does not say how big the file is. Redirects may
// only stay on GitHub release hosts. Errors never include the request
// URL, which can carry a short-lived token.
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
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	idPath := part + ".id"
	id := canonicalUpdateURL(u)
	offset := partialOffset(part, idPath, id, maxBytes)
	if err := os.WriteFile(idPath, []byte(id), 0o600); err != nil {
		return err
	}
	for attempt := 0; attempt < 2; attempt++ {
		retry, err := transferUpdate(ctx, client, rawURL, dest, part, idPath, offset, want, progress, maxBytes)
		if !retry {
			return err
		}
		offset = 0
	}
	os.Remove(part)
	os.Remove(idPath)
	return errors.New("update download: cannot resume")
}

// canonicalUpdateURL is the stable release URL. The query and fragment
// are dropped so a short-lived token is neither stored nor treated as
// a different file. Redirect locations are never used here.
func canonicalUpdateURL(u *url.URL) string {
	clone := *u
	clone.User = nil
	clone.RawQuery = ""
	clone.Fragment = ""
	clone.ForceQuery = false
	return clone.String()
}

// partialOffset is how much of part already belongs to id. Anything
// else is removed so a new release is not appended to an older partial.
func partialOffset(part, idPath, id string, maxBytes int64) int64 {
	body, err := os.ReadFile(idPath)
	info, stErr := os.Stat(part)
	if err != nil || stErr != nil || strings.TrimSpace(string(body)) != id || info.Size() <= 0 || info.Size() > maxBytes {
		os.Remove(part)
		os.Remove(idPath)
		return 0
	}
	return info.Size()
}

// transferUpdate writes one attempt to part. retry means the partial
// could not be continued safely and the caller should fetch the whole
// file once more. A failed or cancelled transfer keeps a non-empty
// partial; a checksum or APK-header failure removes it.
func transferUpdate(ctx context.Context, client *http.Client, rawURL, dest, part, idPath string, offset int64, want []byte, progress func(written, total int64), maxBytes int64) (retry bool, err error) {
	discardPart, discardID := true, true
	var f *os.File
	defer func() {
		if f != nil {
			f.Close()
		}
		if discardPart {
			os.Remove(part)
		}
		if discardID {
			os.Remove(idPath)
		}
	}()
	keep := func() { discardPart, discardID = false, false }

	f, err = os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		if offset > 0 {
			keep()
		}
		return false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		if offset > 0 {
			keep()
		}
		return false, errors.New("update download: refused url")
	}
	req.Header.Set("User-Agent", "xiaomu-mobile/"+Version)
	req.Header.Set("Accept", "application/vnd.android.package-archive, application/octet-stream")
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}
	resp, err := client.Do(req)
	if err != nil {
		if offset > 0 {
			keep()
		}
		return false, downloadError(err)
	}
	defer resp.Body.Close()

	var total int64
	switch resp.StatusCode {
	case http.StatusRequestedRangeNotSatisfiable:
		if offset == 0 {
			return false, fmt.Errorf("update download: HTTP %d", resp.StatusCode)
		}
		if err := f.Close(); err != nil {
			keep()
			return false, err
		}
		f = nil
		if err := commitDownloadedAPK(part, dest, want, progress, offset, offset); err == nil {
			return false, nil
		} else if errors.Is(err, ErrUpdateChecksum) || errors.Is(err, errNotAPK) {
			discardID = false
			return true, nil
		} else {
			keep()
			return false, err
		}
	case http.StatusOK:
		if resp.ContentLength > maxBytes {
			return false, errors.New("update download: file is too large")
		}
		// 200 means the body is the whole file, even if Range was sent.
		if err := f.Truncate(0); err != nil {
			keep()
			return false, err
		}
		offset = 0
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			keep()
			return false, err
		}
		if resp.ContentLength > 0 {
			total = resp.ContentLength
		}
	case http.StatusPartialContent:
		start, _, gotTotal, ok := parseByteContentRange(resp.Header.Get("Content-Range"))
		if !ok || start != offset {
			if offset > 0 {
				discardID = false
				return true, nil
			}
			return false, errors.New("update download: bad range")
		}
		if gotTotal > maxBytes {
			return false, errors.New("update download: file is too large")
		}
		total = gotTotal
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			keep()
			return false, err
		}
	default:
		if offset > 0 {
			keep()
		}
		return false, fmt.Errorf("update download: HTTP %d", resp.StatusCode)
	}

	if offset > maxBytes {
		return false, errors.New("update download: file is too large")
	}
	if progress != nil && offset > 0 {
		progress(offset, total)
	}
	src := &progressReader{
		r:     io.LimitReader(resp.Body, maxBytes+1-offset),
		n:     offset,
		total: total,
		last:  offset,
		fn:    progress,
	}
	n, copyErr := io.Copy(f, src)
	if copyErr != nil {
		if st, stErr := f.Stat(); stErr == nil && st.Size() > 0 {
			_ = f.Sync()
			keep()
		}
		return false, downloadError(copyErr)
	}
	written := offset + n
	if written > maxBytes {
		return false, errors.New("update download: file is too large")
	}
	if err := f.Close(); err != nil {
		if written > 0 {
			keep()
		}
		return false, err
	}
	f = nil
	if err := commitDownloadedAPK(part, dest, want, progress, written, total); err != nil {
		if !errors.Is(err, ErrUpdateChecksum) && !errors.Is(err, errNotAPK) {
			keep()
		}
		return false, err
	}
	return false, nil
}

func commitDownloadedAPK(part, dest string, want []byte, progress func(written, total int64), written, total int64) error {
	if err := apkMagic(part); err != nil {
		return err
	}
	sum, err := hashFile(part)
	if err != nil {
		return err
	}
	if !bytes.Equal(sum, want) {
		return ErrUpdateChecksum
	}
	if err := os.Rename(part, dest); err != nil {
		return err
	}
	if progress != nil {
		progress(written, total)
	}
	return nil
}

func hashFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	return h.Sum(nil), nil
}

func parseByteContentRange(h string) (start, end, total int64, ok bool) {
	h = strings.TrimSpace(h)
	const prefix = "bytes "
	if len(h) < len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return 0, 0, 0, false
	}
	rest := strings.TrimSpace(h[len(prefix):])
	span, totalStr, found := strings.Cut(rest, "/")
	if !found || strings.TrimSpace(totalStr) == "*" {
		return 0, 0, 0, false
	}
	sStr, eStr, found := strings.Cut(span, "-")
	if !found {
		return 0, 0, 0, false
	}
	s, err1 := strconv.ParseInt(strings.TrimSpace(sStr), 10, 64)
	e, err2 := strconv.ParseInt(strings.TrimSpace(eStr), 10, 64)
	t, err3 := strconv.ParseInt(strings.TrimSpace(totalStr), 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || s < 0 || e < s || t <= e {
		return 0, 0, 0, false
	}
	return s, e, t, true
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
		return errNotAPK
	}
	if magic != [4]byte{'P', 'K', 0x03, 0x04} {
		return errNotAPK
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
