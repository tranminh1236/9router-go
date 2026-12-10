import { readFileSync } from "node:fs";
import { join } from "node:path";
import { expect, it, vi } from "vitest";

vi.mock("../../open-sse/utils/proxyFetch.js", () => ({ proxyAwareFetch: vi.fn() }));
import { proxyAwareFetch } from "../../open-sse/utils/proxyFetch.js";
import { getUsageForProvider } from "../../open-sse/services/usage.js";
import { parseQuotaData, getQuotaAvailability } from "../../src/app/(dashboard)/dashboard/usage/components/ProviderLimits/utils.js";

it("matches shared Codex quota windows and dashboard depletion", async () => {
  const fixture = JSON.parse(readFileSync(join(process.env.PROVIDER_FIXTURES, "codex-quota.json")));
  proxyAwareFetch.mockResolvedValueOnce(Response.json(fixture.upstream));
  const response = await getUsageForProvider({ provider: "codex", accessToken: "fixture" });
  expect(response).toEqual(fixture.expected);
  const rows = parseQuotaData("codex", response);
  expect(rows.map(({ used, total, resetAt }) => [used, total, resetAt])).toEqual([
    [65, 100, fixture.expected.quotas.session.resetAt],
    [18, 100, fixture.expected.quotas.weekly.resetAt],
    [100, 100, fixture.expected.quotas.review_session.resetAt],
    [3, 100, null],
  ]);
  expect(getQuotaAvailability(rows)).toBe("depleted");
});
