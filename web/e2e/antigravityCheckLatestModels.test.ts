/**
 * "Check Latest Models" on the Antigravity page must report an upstream
 * rejection instead of logging the operator out.
 *
 * The dashboard's models endpoint mirrored the provider's own status, so an
 * expired Google token came back as HTTP 401. The SPA's API client reads any
 * 401 as an expired dashboard session and navigates to the login screen, and
 * after the re-login it lands on the endpoint tab: the click silently threw the
 * operator off the provider page. The endpoint now answers a gateway error and
 * keeps the upstream status in the message.
 *
 * Driven the way the report described: a real gateway, a real Antigravity
 * connection with a rejected token, one click, then the URL the operator is
 * left on and the message the panel shows.
 */
import { afterAll, beforeAll, describe, expect, test } from 'bun:test'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import type { Page } from '@playwright/test'

import { startDashboard, type Dashboard } from './harness'

const PORT = 20510
/** The upstream probe waits up to 8s before the panel answers. */
const SLOW = 60_000
const REPO = resolve(import.meta.dirname, '../..')
const TOKEN = 'fixture-antigravity-token'
const PROJECT = 'e2e-proj'
const calls: Array<{ method: string; path: string; authenticated: boolean; project: string }> = []

async function buildGateway(dir: string): Promise<string> {
  // The added Go source exists only in this binary. The regular build has
  // neither the override nor an environment variable for its target.
  const overlay = join(dir, 'overlay.json')
  await Bun.write(overlay, JSON.stringify({
    Replace: {
      [join(REPO, 'internal/handlers/dashboard/antigravity_e2e_fixture.go')]:
        join(import.meta.dirname, 'fixtures/antigravity_probe.go.txt'),
    },
  }))
  const binary = join(dir, process.platform === 'win32' ? 'gateway.exe' : 'gateway')
  const processHandle = Bun.spawn(['go', 'build', '-overlay', overlay, '-o', binary, './cmd/9router-go'], {
    cwd: REPO,
    stderr: 'inherit',
  })
  if (await processHandle.exited !== 0) throw new Error('failed to build the Antigravity fixture gateway')
  return binary
}

let app: Dashboard
let page: Page
let fixture: ReturnType<typeof Bun.serve> | undefined
let scratch: string | undefined

beforeAll(async () => {
  scratch = mkdtempSync(join(tmpdir(), '9router-antigravity-e2e-'))
  const binary = await buildGateway(scratch)
  fixture = Bun.serve({
    hostname: '127.0.0.1',
    port: 0,
    async fetch(request) {
      const path = new URL(request.url).pathname
      if (path !== '/v1internal:fetchAvailableModels' || request.method !== 'POST') {
        return new Response(null, { status: 404 })
      }
      const body = await request.json() as { project: string }
      calls.push({
        method: request.method,
        path,
        authenticated: request.headers.get('authorization') === `Bearer ${TOKEN}`,
        project: body.project,
      })
      return Response.json({ error: { message: 'fixture token rejected' } }, { status: 401 })
    },
  })
  app = await startDashboard(PORT, { binary, env: { E2E_ANTIGRAVITY_PORT: String(fixture.port) } })
  page = app.page
  // One Antigravity connection whose Google token is already rejected — the
  // state every OAuth connection drifts into. authType oauth keeps the access
  // token in `data`, which is what the models branch reads.
  const res = await page.request.post(`${app.baseURL}/api/connections`, {
    data: {
      provider: 'antigravity',
      authType: 'oauth',
      name: 'e2e-antigravity',
      data: { accessToken: TOKEN, providerSpecificData: { projectId: PROJECT } },
    },
  })
  if (!res.ok()) throw new Error(`seed antigravity: ${res.status()} ${await res.text()}`)
}, 180_000)

afterAll(async () => {
  try {
    await app?.stop()
  } finally {
    fixture?.stop(true)
    if (scratch) rmSync(scratch, { recursive: true, force: true })
  }
})

describe('Check Latest Models on Antigravity', () => {
  test('an upstream rejection keeps the operator on the provider page', async () => {
    await page.goto(`${app.baseURL}/dashboard/providers/antigravity`)

    const button = page.getByRole('button', { name: /Check Latest Models/i })
    // The toolbar only renders once the connection poll has answered, so the
    // wait is about the page settling rather than the button being late work.
    await button.waitFor({ state: 'visible', timeout: 15_000 })
    await button.click()

    await page.getByText(/failed to fetch models: 401/i).waitFor({ timeout: 25_000 })
    expect(new URL(page.url()).pathname).toBe('/dashboard/providers/antigravity')
    expect((await page.request.get(`${app.baseURL}/api/settings`)).ok()).toBe(true)
    expect(calls).toEqual([{
      method: 'POST',
      path: '/v1internal:fetchAvailableModels',
      authenticated: true,
      project: PROJECT,
    }])
  }, SLOW)
})