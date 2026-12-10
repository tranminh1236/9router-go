### Fixed

- Back off on explicit quota signals in upstream HTTP 413 and 503 responses before committing a combo stream ([decolua/9router@89cc5698](https://github.com/decolua/9router/commit/89cc56984d7fbbb285274b6a480c5869fff9803e)).
- Strip unsupported `uniqueItems` constraints at Codex dispatch while preserving named schema entries and literal data ([decolua/9router@9e44d6cc](https://github.com/decolua/9router/commit/9e44d6cc29ed9ecb29663ea02de71dab9184bc25)).

- Preserve structured HTTP 413 size errors and attach Retry-After from the selected terminal quota slot.
- Record direct System One request usage in history and daily statistics while keeping internal Smart Router decisions separate.

- Preserve OpenDesign reasoning on Chat SSE, and retain the usage counts reported in a separate upstream trailer (decolua/9router@9fe7ccb0).
- Send the configured Kiro credential type on catalog refresh and omit stale profile parameters for API keys (decolua/9router@ba2bbd68).

- Keep Kiro catalog credentials on the allowlisted service origin by refusing redirects.

- Apply provider account and model cooldowns to Grok audio and Desearch, and normalize Desearch queries like the Node gateway.
- Filter sparse usage rollups by calendar date and preserve Codex quota flags and reset precision.

### Added

- Register `ocg/jev-1.14` as an OpenCode Go System One decision model for Smart Router ([decolua/9router@78b84935](https://github.com/decolua/9router/commit/78b84935d718c7fdd78c332c7d71c50b784ebebb)).

- Route eligible GPT Image generation to the native Codex Images endpoint and return usage for JSON, SSE and binary clients (decolua/9router v0.5.131).
- Show OpenCode Go rolling, weekly and monthly quota windows in the dashboard API (decolua/9router@7ef6df56).
- Add Grok speech synthesis and file transcription (decolua/9router@daba1e00).
- Add Desearch web search and fixed balance verification (decolua/9router@99cbcc8a).
- Port the Gemini Live PCM upload protocol and transcription-only model (decolua/9router@34a51924).
- Return validated native Codex image URLs with usage on JSON and SSE responses (decolua/9router@c430752d).
