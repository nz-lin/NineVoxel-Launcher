package download

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"example.com/ninevoxel/launcher/internal/source"
)

type verifySink struct {
	mu          sync.Mutex
	failFirst   bool
	verifyCalls int
	writes      int
}

func (s *verifySink) Open(_ context.Context, _ Task, _ int64, _ bool) (StagingWriter, error) {
	return &verifyWriter{sink: s}, nil
}

func (s *verifySink) VerifyTask(_ context.Context, _ Task) *Error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verifyCalls++
	if s.failFirst {
		s.failFirst = false
		return newInputError(ErrorCodeVerify, "checksum mismatch")
	}
	return nil
}

type verifyWriter struct{ sink *verifySink }

func (w *verifyWriter) Write(p []byte) (int, error) {
	w.sink.mu.Lock()
	w.sink.writes += len(p)
	w.sink.mu.Unlock()
	return len(p), nil
}
func (w *verifyWriter) Flush() error { return nil }
func (w *verifyWriter) Close() error { return nil }

func autoSelector(mode *source.Mode) *source.Selector {
	return source.NewSelector(source.SelectorOptions{
		ModeProvider:    func() source.Mode { return *mode },
		BMCLAPIInterval: -1,
	})
}

func TestTransferAutoModePrefersOfficialAndFallsBack(t *testing.T) {
	mode := source.ModeAuto
	selector := autoSelector(&mode)
	roundTripper := &stubRoundTripper{fn: func(request *http.Request) (*http.Response, error) {
		if request.URL.Hostname() == defaultMirrorHost {
			return stubResponse(200, "mirror-body", 11, nil), nil
		}
		return stubResponse(503, "", 0, nil), nil
	}}
	transport := NewHTTPTransport(HTTPTransportOptions{
		RoundTripper: roundTripper,
		Registry:     NewSourceRegistryForMode(source.ModeAuto),
		Selector:     selector,
		Sink:         &fakeStagingSink{},
	})
	var observed []string
	task := Task{
		SourceURI: officialLibraryURL, ExpectedSize: 11,
		onSource: func(provider string, fallback bool) {
			observed = append(observed, provider)
		},
	}
	result := transport.Transfer(context.Background(), task)
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if result.Provider != source.ProviderBMCLAPI || !result.Fallback {
		t.Fatalf("result provider/fallback = %q/%v", result.Provider, result.Fallback)
	}
	if roundTripper.count() != 2 || roundTripper.request(0).URL.Hostname() != "libraries.minecraft.net" ||
		roundTripper.request(1).URL.Hostname() != defaultMirrorHost {
		t.Fatalf("unexpected requests: count=%d hosts=%v", roundTripper.count(),
			[]string{roundTripper.request(0).URL.Hostname(), roundTripper.request(1).URL.Hostname()})
	}
	if len(observed) != 2 || observed[0] != "official" || observed[1] != "bmclapi" {
		t.Fatalf("observed providers = %v", observed)
	}
}

func TestTransferVerificationFailureFallsBackToNextCandidate(t *testing.T) {
	mode := source.ModeBMCLAPI
	selector := autoSelector(&mode)
	sink := &verifySink{failFirst: true}
	roundTripper := &stubRoundTripper{fn: func(*http.Request) (*http.Response, error) {
		return stubResponse(200, "0123456789", 10, nil), nil
	}}
	transport := NewHTTPTransport(HTTPTransportOptions{
		RoundTripper: roundTripper,
		Registry:     NewSourceRegistryForMode(source.ModeBMCLAPI),
		Selector:     selector,
		Sink:         sink,
	})
	result := transport.Transfer(context.Background(), Task{SourceURI: officialLibraryURL, ExpectedSize: 10})
	if result.Err != nil {
		t.Fatalf("second candidate should succeed: %v", result.Err)
	}
	if result.Provider != source.ProviderOfficial || !result.Fallback {
		t.Fatalf("result = %+v, want official fallback", result)
	}
	if sink.verifyCalls != 1 || roundTripper.count() != 2 {
		t.Fatalf("verifyCalls=%d requests=%d", sink.verifyCalls, roundTripper.count())
	}
}

func TestTransferDoesNotResumeAcrossProviders(t *testing.T) {
	mode := source.ModeAuto
	selector := autoSelector(&mode)
	roundTripper := &stubRoundTripper{fn: func(request *http.Request) (*http.Response, error) {
		if request.Header.Get("Range") != "" {
			t.Fatalf("switch provider must not send old Range header: %s", request.Header.Get("Range"))
		}
		return stubResponse(200, "0123456789", 10, nil), nil
	}}
	transport := NewHTTPTransport(HTTPTransportOptions{
		RoundTripper: roundTripper,
		Registry:     NewSourceRegistryForMode(source.ModeAuto),
		Selector:     selector,
		Sink:         &fakeStagingSink{},
	})
	result := transport.Transfer(context.Background(), Task{
		SourceURI: officialLibraryURL, ExpectedSize: 10, RangeStart: 5,
		ETag: `"old"`, LastModified: "Mon, 02 Jan 2006 15:04:05 GMT", SourceProvider: "bmclapi",
	})
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if result.Provider != source.ProviderOfficial {
		t.Fatalf("provider = %q", result.Provider)
	}
}

func TestTransferRateLimitDoesNotLongCoolDown(t *testing.T) {
	mode := source.ModeBMCLAPI
	selector := autoSelector(&mode)
	var mu sync.Mutex
	bmclCalls := 0
	roundTripper := &stubRoundTripper{fn: func(request *http.Request) (*http.Response, error) {
		if request.URL.Hostname() == defaultMirrorHost {
			mu.Lock()
			bmclCalls++
			call := bmclCalls
			mu.Unlock()
			if call == 1 {
				return stubResponse(429, "", 0, nil), nil
			}
			return stubResponse(200, strings.Repeat("m", 10), 10, nil), nil
		}
		return stubResponse(200, strings.Repeat("o", 10), 10, nil), nil
	}}
	transport := NewHTTPTransport(HTTPTransportOptions{
		RoundTripper: roundTripper,
		Registry:     NewSourceRegistryForMode(source.ModeBMCLAPI),
		Selector:     selector,
		Sink:         &fakeStagingSink{},
	})
	task := Task{SourceURI: officialLibraryURL, ExpectedSize: 10}
	if result := transport.Transfer(context.Background(), task); result.Err != nil {
		t.Fatal(result.Err)
	}
	if result := transport.Transfer(context.Background(), task); result.Err != nil {
		t.Fatal(result.Err)
	}
	if roundTripper.request(2).URL.Hostname() != defaultMirrorHost {
		t.Fatalf("429 without Retry-After should not cool down BMCLAPI: last host=%s", roundTripper.request(2).URL.Hostname())
	}
}

func TestTransferAutoHeaderTimeoutSwitchesToMirror(t *testing.T) {
	mode := source.ModeAuto
	selector := autoSelector(&mode)
	roundTripper := &stubRoundTripper{fn: func(request *http.Request) (*http.Response, error) {
		if request.URL.Hostname() == defaultMirrorHost {
			return stubResponse(200, "mirror-ok", 9, nil), nil
		}
		<-request.Context().Done()
		return nil, request.Context().Err()
	}}
	transport := NewHTTPTransport(HTTPTransportOptions{
		RoundTripper:      roundTripper,
		Registry:          NewSourceRegistryForMode(source.ModeAuto),
		Selector:          selector,
		Sink:              &fakeStagingSink{},
		AutoHeaderTimeout: 20 * time.Millisecond,
	})
	result := transport.Transfer(context.Background(), Task{SourceURI: officialLibraryURL, ExpectedSize: 9})
	if result.Err != nil {
		t.Fatalf("auto mode should switch after header timeout: %v", result.Err)
	}
	if result.Provider != source.ProviderBMCLAPI || !result.Fallback {
		t.Fatalf("result = %+v", result)
	}
}

func TestAggregatePlanSourceAndTaskView(t *testing.T) {
	children := []Task{
		{SourceProvider: "bmclapi", SourceFallback: false},
		{SourceProvider: "official", SourceFallback: true},
	}
	provider, fallback := aggregatePlanSource(children)
	if provider != "mixed" || !fallback {
		t.Fatalf("aggregatePlanSource = %q/%v", provider, fallback)
	}
	view := taskToView(Task{ID: "t1", SourceProvider: "bmclapi", SourceFallback: true})
	if view.SourceProvider != "bmclapi" || !view.SourceFallback {
		t.Fatalf("taskToView source = %q/%v", view.SourceProvider, view.SourceFallback)
	}
}
