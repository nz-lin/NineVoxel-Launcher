package loader

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestFetchQuiltClientProfileNotFoundIsReportedAsUnavailableCombination(t *testing.T) {
	const endpoint = "https://meta.quiltmc.org/v3/versions/loader/26.4.1/0.30.2/profile/json"
	original := metadataHTTPClientFactory
	metadataHTTPClientFactory = func() *http.Client {
		return &http.Client{Transport: metadataRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != endpoint {
				t.Fatalf("request URL = %q, want %q", request.URL, endpoint)
			}
			return &http.Response{
				StatusCode: http.StatusNotFound,
				Body:       http.NoBody,
				Header:     make(http.Header),
				Request:    request,
			}, nil
		})}
	}
	t.Cleanup(func() { metadataHTTPClientFactory = original })

	_, appErr := fetchClientProfile(context.Background(), "", KindQuilt, "26.4.1", "0.30.2")
	if appErr == nil {
		t.Fatal("expected the missing official client profile to fail")
	}
	if appErr.Code != ErrorCodeProfile || appErr.Retryable {
		t.Fatalf("error = %#v, want non-retryable profile-unavailable error", appErr)
	}
	for _, phrase := range []string{"Quilt 官方暂未提供", "26.4.1", "0.30.2", "客户端安装配置"} {
		if !strings.Contains(appErr.Message, phrase) {
			t.Fatalf("message %q does not contain %q", appErr.Message, phrase)
		}
	}
}

func TestFetchQuiltClientProfileKeepsNetworkFailuresRetryable(t *testing.T) {
	const endpoint = "https://meta.quiltmc.org/v3/versions/loader/26.4.1/0.30.2/profile/json"
	original := metadataHTTPClientFactory
	metadataHTTPClientFactory = func() *http.Client {
		return &http.Client{Transport: metadataRoundTripFunc(func(request *http.Request) (*http.Response, error) {
			if request.URL.String() != endpoint {
				t.Fatalf("request URL = %q, want %q", request.URL, endpoint)
			}
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Body:       http.NoBody,
				Header:     make(http.Header),
				Request:    request,
			}, nil
		})}
	}
	t.Cleanup(func() { metadataHTTPClientFactory = original })

	_, appErr := fetchClientProfile(context.Background(), "", KindQuilt, "26.4.1", "0.30.2")
	if appErr == nil || appErr.Code != ErrorCodeProfile || !appErr.Retryable {
		t.Fatalf("error = %#v, want retryable profile fetch error", appErr)
	}
	if strings.Contains(appErr.Message, "暂未提供") {
		t.Fatalf("transient HTTP error was incorrectly reported as an unsupported combination: %q", appErr.Message)
	}
}

func TestFetchFabricClientProfileNotFoundRemainsGenericRetryableError(t *testing.T) {
	metadataTestClient(t, map[string]string{})
	_, appErr := fetchClientProfile(context.Background(), "", KindFabric, "26.4.1", "0.20.1")
	if appErr == nil || appErr.Code != ErrorCodeProfile || !appErr.Retryable {
		t.Fatalf("error = %#v, want retryable Fabric profile fetch error", appErr)
	}
	if strings.Contains(appErr.Message, "Quilt") {
		t.Fatalf("Fabric error must not contain Quilt-specific guidance: %q", appErr.Message)
	}
}
