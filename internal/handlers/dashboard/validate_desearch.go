package dashboard

import (
	"context"
	"fmt"
	"net/http"

	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/log"
)

func validateDesearchKey(ctx context.Context, endpoint, key string) validateOutcome {
	const unavailable = "Unable to reach Desearch to verify API key"
	if key == "" {
		return validateOutcome{supported: true, message: "Invalid API key"}
	}
	ctx, cancel := context.WithTimeout(ctx, validateProbeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return validateOutcome{supported: true, message: unavailable}
	}
	req.Header.Set("Authorization", key)
	client, _ := ctx.Value(probeClientKey{}).(*http.Client)
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := handlerutil.WithoutRedirects(client).Do(req)
	if err != nil {
		return validateOutcome{supported: true, message: unavailable}
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			log.Debug("dashboard", "could not close Desearch balance response body", "error", err)
		}
	}()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return validateOutcome{supported: true, valid: true}
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return validateOutcome{supported: true, message: "Invalid API key"}
	case resp.StatusCode < 400:
		return validateOutcome{supported: true, message: unavailable}
	default:
		return validateOutcome{supported: true, message: fmt.Sprintf("Unable to verify API key (Desearch returned %d)", resp.StatusCode)}
	}
}
