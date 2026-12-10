package handlerutil

import "net/http"

// WithoutRedirects copies a client for a fixed-endpoint request. An upstream
// redirect comes back as a response without modifying the shared client.
func WithoutRedirects(client *http.Client) *http.Client {
	copy := *client
	copy.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}
