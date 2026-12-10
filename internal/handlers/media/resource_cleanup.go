package media

import (
	"io"

	"9router/proxy/internal/log"
)

// closeMediaResource reports cleanup failures without replacing the operation's
// result, which may already have been sent to the client.
func closeMediaResource(resource io.Closer, description string) {
	if err := resource.Close(); err != nil {
		log.Debug("media", "could not close "+description, "error", err)
	}
}
