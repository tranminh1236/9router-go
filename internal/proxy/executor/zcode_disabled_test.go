package executor

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"9router/proxy/internal/providers"
	"9router/proxy/internal/proxy"
)

func TestZcodeStartPlanRefusesLocally(t *testing.T) {
	var calls atomic.Int32
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer mock.Close()

	for _, stream := range []bool{false, true} {
		w := httptest.NewRecorder()
		err := ForwardZcode(w, &Request{
			Ctx: t.Context(), Client: mock.Client(), Config: &providers.ProviderConfig{BaseURL: mock.URL},
			APIKey: "synthetic-plan-credential", IsStream: stream,
		})
		var failure *proxy.UpstreamError
		if !errors.As(err, &failure) || !failure.Local || failure.StatusCode != http.StatusNotImplemented {
			t.Fatalf("stream %t: expected a local 501, got %v", stream, err)
		}
		if w.Body.Len() != 0 {
			t.Fatal("executor wrote a response before returning its local refusal")
		}
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("disabled lane made %d upstream requests", got)
	}
}
