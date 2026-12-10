package proxy

import (
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
)

func TestProxyConnectDoesNotReplayPOST(t *testing.T) {
	for _, tc := range []struct {
		name, body       string
		sendOnce, commit bool
	}{
		{name: "transport-eof", body: `{"operation":"fixture"}`},
		{name: "send-once-eof", body: `{"operation":"fixture"}`, sendOnce: true},
		{name: "response-committed", body: `{"operation":"fixture"}`, commit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts, tunnels atomic.Int32
			upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_, _ = io.WriteString(w, "warm")
					return
				}
				raw, _ := io.ReadAll(r.Body)
				if r.Method != http.MethodPost || string(raw) != tc.body {
					t.Errorf("unexpected request: %s %q", r.Method, raw)
				}
				posts.Add(1)
				if tc.commit {
					w.Header().Set("Content-Length", "30")
					_, _ = io.WriteString(w, "partial")
					w.(http.Flusher).Flush()
					return
				}
				conn, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = conn.Close()
			}))
			defer upstream.Close()
			origin, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodConnect || r.Host != origin.Host {
					t.Errorf("unexpected CONNECT target: %s %q", r.Method, r.Host)
					http.Error(w, "fixture CONNECT rejected", http.StatusBadRequest)
					return
				}
				tunnels.Add(1)
				remote, err := net.Dial("tcp", origin.Host)
				if err != nil {
					t.Error(err)
					http.Error(w, "fixture connect failed", http.StatusBadGateway)
					return
				}
				defer remote.Close()
				local, _, err := w.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				defer local.Close()
				_, _ = io.WriteString(local, "HTTP/1.1 200 Connection Established\r\n\r\n")
				done := make(chan struct{})
				go func() {
					_, _ = io.Copy(remote, local)
					_ = remote.Close()
					close(done)
				}()
				_, _ = io.Copy(local, remote)
				_ = local.Close()
				<-done
			}))
			defer proxy.Close()
			proxyURL, _ := url.Parse(proxy.URL)
			transport := upstream.Client().Transport.(*http.Transport).Clone()
			transport.Proxy = http.ProxyURL(proxyURL)
			defer transport.CloseIdleConnections()
			client := &http.Client{Transport: transport}

			warm, err := client.Get(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			_, _ = io.Copy(io.Discard, warm.Body)
			_ = warm.Body.Close()

			forward := DoRequest
			if tc.sendOnce {
				forward = SendOnce
			}
			resp, err := forward(t.Context(), client, http.MethodPost, upstream.URL, nil, []byte(tc.body))
			if tc.commit {
				if err != nil || resp.StatusCode != http.StatusOK {
					t.Fatalf("committed response missing: %v", err)
				}
				got, readErr := io.ReadAll(resp.Body)
				_ = resp.Body.Close()
				if string(got) != "partial" || !errors.Is(readErr, io.ErrUnexpectedEOF) {
					t.Fatalf("body %q and read error %v", got, readErr)
				}
			} else if err == nil || resp != nil {
				if resp != nil {
					_ = resp.Body.Close()
				}
				t.Fatal("ambiguous result must be returned as an error")
			}
			if posts.Load() != 1 || tunnels.Load() != 1 {
				t.Fatalf("got %d POSTs through %d CONNECT tunnels, want one of each", posts.Load(), tunnels.Load())
			}
		})
	}
}

func TestProxySendOncePreservesRedirect(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Redirect(w, r, "/next", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()
	resp, err := SendOnce(t.Context(), srv.Client(), http.MethodPost, srv.URL, nil, []byte(`{"operation":"fixture"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || hits.Load() != 1 {
		t.Fatalf("status=%d hits=%d", resp.StatusCode, hits.Load())
	}
}

func TestProxySendOnceKeepsProxyRefusal(t *testing.T) {
	var proxyCalls, directCalls int
	client := &http.Client{Transport: &FallbackTransport{
		Base: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			proxyCalls++
			_ = req.Body.Close()
			return &http.Response{StatusCode: http.StatusForbidden,
				Header: http.Header{"Content-Type": {"text/plain"}},
				Body:   io.NopCloser(http.NoBody)}, nil
		}),
		Direct: roundTripperFunc(func(req *http.Request) (*http.Response, error) {
			directCalls++
			_ = req.Body.Close()
			return nil, errors.New("direct fixture called")
		}),
	}}
	resp, err := SendOnce(t.Context(), client, http.MethodPost, "http://fixture.invalid", nil, []byte(`{"operation":"fixture"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || proxyCalls != 1 || directCalls != 0 {
		t.Fatalf("status=%d proxied=%d direct=%d", resp.StatusCode, proxyCalls, directCalls)
	}
}
