package proxy

import (
	"context"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// Bound each upstream wait, not the length of a movie or a live stream. The
// timer stops while writing to AVPlayer, which may deliberately pause reads.
func (p *Proxy) doWithTimeout(req *http.Request, limit time.Duration) (resp *http.Response, err error) {
	timeout := p.readTimeout
	if timeout <= 0 {
		timeout = upstreamIdleTimeout
	}
	if limit > 0 && limit < timeout {
		timeout = limit
	}
	ctx, cancel := context.WithCancelCause(req.Context())
	timer := time.AfterFunc(timeout, func() { cancel(errUpstreamTimeout) })
	defer func() {
		timer.Stop()
		if resp == nil {
			cancel(nil)
		}
	}()
	resp, err = p.client.Do(req.WithContext(ctx))
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			err = cause
		}
		return nil, err
	}
	body := &idleBody{ReadCloser: resp.Body, ctx: ctx, cancel: cancel, timer: timer, timeout: timeout}
	if req.Method == http.MethodGet && resp.StatusCode >= 200 && resp.StatusCode < 300 {
		body.downloaded, _ = req.Context().Value(downloadCounterKey{}).(*atomic.Int64)
	}
	resp.Body = body
	return resp, nil
}

type idleBody struct {
	io.ReadCloser
	ctx        context.Context
	cancel     context.CancelCauseFunc
	timer      *time.Timer
	timeout    time.Duration
	downloaded *atomic.Int64
}

func (b *idleBody) Read(buf []byte) (int, error) {
	b.timer.Reset(b.timeout)
	n, err := b.ReadCloser.Read(buf)
	b.timer.Stop()
	if n > 0 && b.downloaded != nil {
		b.downloaded.Add(int64(n))
	}
	if err != nil {
		if cause := context.Cause(b.ctx); cause != nil {
			err = cause
		}
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	b.cancel(nil)
	return b.ReadCloser.Close()
}
