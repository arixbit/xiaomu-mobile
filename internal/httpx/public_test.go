package httpx

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPublicHTTPSPolicy(t *testing.T) {
	for _, raw := range []string{"http://example.com", "https://user@example.com", "https://localhost", "https://x.lan.", "https://localhost.local", "https://127.1", "https://[fc00::1]", "https://[::ffff:127.0.0.1]", "https://169.254.169.254", "https://100.64.0.1", "https://[2002::1]", "https://[64:ff9b::1]"} {
		if PublicHTTPS(raw) {
			t.Errorf("accepted %s", raw)
		}
	}
	if !PublicHTTPS("https://example.com/a") {
		t.Fatal("public hostname refused")
	}
	client := NewPublicClient(time.Second)
	defer client.CloseIdleConnections()
	transport := client.Transport.(publicTransport)
	if transport.Proxy != nil || transport.DialTLSContext != nil {
		t.Fatal("unexpected dial path")
	}
	for _, address := range []string{"127.0.0.1:443", "10.1.2.3:443", "192.168.0.1:443", "[::1]:443", "[fe80::1]:443", "[::ffff:172.16.0.1]:443"} {
		conn, err := transport.DialContext(t.Context(), "tcp", address)
		if conn != nil {
			conn.Close()
		}
		if !errors.Is(err, ErrPublicHTTPS) {
			t.Fatalf("%s: %v", address, err)
		}
	}
}

func TestPublicRedirectBlocked(t *testing.T) {
	// Redirect a synthetic public origin using a local TLS fixture. Only
	// the first dial is replaced. Subsequent targets must fail before dial.
	for _, target := range []string{"https://127.0.0.1/private", "http://example.com/downgrade"} {
		first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target, 302) }))
		client := NewPublicClient(time.Second)
		tr := client.Transport.(publicTransport)
		tr.TLSClientConfig = first.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
		tr.TLSClientConfig.ServerName = "example.com"
		tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
			if addr != "example.com:443" {
				t.Error("redirect reached dialer")
				return nil, errors.New("unexpected peer")
			}
			return (&net.Dialer{}).DialContext(ctx, network, first.Listener.Addr().String())
		}
		_, err := client.Get("https://example.com/start")
		first.Close()
		client.CloseIdleConnections()
		if !errors.Is(err, ErrPublicHTTPS) {
			t.Fatal(err)
		}
	}
}
