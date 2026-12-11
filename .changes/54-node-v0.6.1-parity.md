### Added
- API key notes, expiry at creation, and hard USD or token limits that reset on local calendar boundaries. Mirrors the portable fields from decolua/9router@7dc92335 and @8c6fb55a.
- Direct MiniMax M4 support and global account model discovery from both documented model APIs, based on decolua/9router@7bf4dac6 and @bf0ad380.

### Fixed
- OpenRouter speech uses the dedicated endpoint with namespaced model and voice IDs (decolua/9router@689b2138).
- Codex checks for overload through the stream preamble, and omits unsupported regex lookarounds from tool schema constraints (decolua/9router@33b7b0e7 and @1eca47b4).
- Stalled Responses JSON reads return 504 before writing a reply (decolua/9router@dbbb5c57).
- Muse Ember 1.1 Free uses the Console Go Responses API without stop sequences (decolua/9router@0ebbb1b9).
- Fresh usage can clear a previously observed 429 on Codex or OpenCode Go/Zen (decolua/9router@d70dace4).
