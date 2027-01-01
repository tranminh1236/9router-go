### Added

- Port Voyage 4 text embeddings and supported retrieval options from decolua/9router@22f79967.

### Fixed

- Keep disabled providers and models out of the Combo picker and respect provider wildcards in the model catalog (decolua/9router@fd8b3b6e).
- Prevent video creation replay after an ambiguous transport failure and return HTTP 410 for retired Stability AI image generation (decolua/9router@804f7fb2 and decolua/9router@de48c87b).
- Expose Vercel AI Gateway reasoning deltas and serve valid Ollama web-fetch JSON independently of the upstream MIME label (decolua/9router@4ce08eec and decolua/9router@58658ba1).
- Keep Qwen4-35B-A3B image/video input and model limits on the Alibaba and QwenCloud API lanes (decolua/9router@275f564d).
- Report Headroom status failures in Token Saver and translate the affected VI/EN dashboard controls (decolua/9router@6e586a7a and decolua/9router@961ba3d8).
