package executor

import (
	"net/http"

	"9router/proxy/internal/proxy"
)

// ForwardZcode refuses the start-plan lane locally. It has no supported
// request contract independent of recorded client identity data. Keeping the
// registration prevents existing connections from falling through to another
// executor. The GLM coding-plan executor remains a separate route.
func ForwardZcode(_ http.ResponseWriter, _ *Request) error {
	return &proxy.UpstreamError{
		StatusCode: http.StatusNotImplemented,
		Body:       []byte(`{"error":{"message":"ZCode start-plan inference is unavailable in this build","type":"server_error","code":"provider_unavailable"}}`),
		Local:      true,
	}
}
