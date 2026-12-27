package httpclient

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestUseHTTP11AvoidsHTTP2ALPN(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 1 || r.ProtoMinor != 1 {
			t.Errorf("server received %s, want HTTP/1.1", r.Proto)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()

	transport := server.Client().Transport.(*http.Transport).Clone()
	client := &http.Client{Transport: UseHTTP11(transport)}
	response, err := client.Get(server.URL)
	if err != nil {
		t.Fatalf("GET failed: %v", err)
	}
	defer response.Body.Close()
	if response.ProtoMajor != 1 || response.ProtoMinor != 1 {
		t.Fatalf("client received %s, want HTTP/1.1", response.Proto)
	}
	if got := transport.TLSClientConfig.NextProtos; len(got) != 1 || got[0] != "http/1.1" {
		t.Fatalf("ALPN = %v, want [http/1.1]", got)
	}
}

func TestUseHTTP11PreservesTLSVerificationAndProxy(t *testing.T) {
	proxy := func(*http.Request) (*url.URL, error) { return nil, nil }
	config := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: "example.test"}
	transport := UseHTTP11(&http.Transport{Proxy: proxy, TLSClientConfig: config})
	if transport.Proxy == nil {
		t.Fatal("proxy function was cleared")
	}
	if transport.TLSClientConfig == config {
		t.Fatal("TLS config was mutated in place")
	}
	if transport.TLSClientConfig.InsecureSkipVerify || transport.TLSClientConfig.MinVersion != tls.VersionTLS12 || transport.TLSClientConfig.ServerName != "example.test" {
		t.Fatalf("TLS verification settings were not preserved: %#v", transport.TLSClientConfig)
	}
	if got := config.NextProtos; len(got) != 0 {
		t.Fatalf("input TLS config was mutated: %v", got)
	}
}
