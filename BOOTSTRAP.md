# Public bootstrap

This source snapshot preserves the MIT license and attribution of the Node project and Go port. It contains no inherited Git history. The original integration branch remains the source for maintaining upstream ancestry.

| Source | Revision |
| --- | --- |
| decolua/9router Node v0.5.128 | `1f3117cd4102fa576654301a7d7f7b207361492b` |
| luqman-v1/9router-go v1.9.18 | `2169b7039c21ab27e5ba480899c2e0654ebc871e` |
| Go upstream integration checkpoint | `ff1f72287330bb5a2115766dd4f01323b3db227a` |
| Reviewed Go candidate | `24d56d921d5a09a41774c40f47c5483cd4939e0d` |
| Reviewed delivery documents | `212c388670c881128c1385b858afbc3aa0131912` |

Continue synchronization on a private working branch with the original upstream history. Compare against the checkpoint and reviewed source above, copy only the reviewed public delta to this line, and run the pinned [P0 runbook](docs/parity/p0-runbook.md) on the new public commit. Keep the historical docs and their results tied to the revisions they record.

## ZCode start-plan availability

The dedicated start-plan inference route returns a local HTTP 501 for existing
connections. This bootstrap removes its recorded identity asset and does not
substitute a synthetic client identity. The GLM/Z.ai coding-plan routes remain
available through their existing providers. ZCode inference can be reconsidered
once an independently documented, authorized request contract is available.

The preceding public bootstrap was 022843b19e9546d6961a3836094f42e3a7b91997.
This snapshot retains the source references above and starts a new root history.
It also omits the inherited PGO profile, whose decompressed source paths came
from a local build. The public build uses Go's default unprofiled compilation.

## Operator-supplied configuration

| Configuration | Behavior with no value |
| --- | --- |
| `ANTIGRAVITY_OAUTH_CLIENT_SECRET` | Antigravity and AGY ACP OAuth exchange and refresh are unavailable. Configure credentials for the authorized client. The existing client ID override remains available |
| `GEMINI_CLI_OAUTH_CLIENT_SECRET`, `IFLOW_OAUTH_CLIENT_SECRET` | Affected OAuth login and refresh are unavailable. Public client IDs and their existing overrides remain available |
| `AUTOCLAW_APP_KEY` | New OAuth onboarding requires a configured app key. Existing connections can use their own configured app key. OAuth, refresh, inference and quota checks require a key from one of those sources |
| `EDGE_TTS_VOICES_CLIENT_TOKEN` | Edge voice catalog discovery is unavailable. Other media providers retain their own configuration |
| `UPDATE_URL`, `UPDATE_REPO` | This build has no update channel. Use an artifact pinned by revision and digest. Enable automatic installation only after source and artifact verification are approved |

Set values through the service environment or an operator-managed credential system. The OAuth routes use the same protocol and token endpoints when configured. Existing access grants may require re-authorization if the owner chooses a different OAuth client. No live credential or provider request is required for local validation.

## Publication gates

Run Core CI and P0 according to their pinned workflow and the [runbook](docs/parity/p0-runbook.md). This snapshot ships source, synthetic tests and allowlisted parity statistics. Historical UI captures, DB/export examples and unreviewed runtime credentials are excluded. Existing provider icons, application icons and fonts are shipped as UI assets. Raster text/EXIF metadata was removed without re-encoding pixels. Color profiles and their copyright notices were retained.

Owner approval is required for the public commit identity, first push, workflow activation and actual GitHub runner verification. Select a private canary, approved test accounts and artifact/rollback plan before a live smoke. Ollama native and PostgreSQL retain separate scope gates. [Workflow policy](docs/parity/public-workflows.md)
