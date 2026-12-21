import { afterAll, beforeAll, test, expect } from 'bun:test'
import { mkdirSync } from 'node:fs'
import { resolve } from 'node:path'
import { startDashboard, type Dashboard } from './harness'

let app: Dashboard
const shots = resolve(import.meta.dirname, '..', '..', 'docs', 'screenshots')
beforeAll(async () => {
  app = await startDashboard(0, { language: 'default' })
  await app.page.route('**/api/analytics/headroom*', route => route.fulfill({
    status: 200, contentType: 'application/json',
    body: JSON.stringify({ requests: 12, beforeTokens: 10000, afterTokens: 6200, savedTokens: 3800, reductionPct: 38, estimated: true, period: 'today' }),
  }))
}, 20000)
afterAll(async () => { await app.stop() })

test('Headroom Go card shows period totals at desktop and mobile widths', async () => {
  mkdirSync(shots, { recursive: true })
  for (const [name, width, height] of [['desktop', 1440, 900], ['mobile', 390, 844]] as const) {
    await app.page.setViewportSize({ width, height })
    await app.page.goto(`${app.baseURL}/dashboard/usage`)
    const card = app.page.getByRole('region', { name: 'Token tiết kiệm nhờ Headroom Go' })
    await card.getByText('3.800').waitFor({ state: 'visible' })
    expect(await card.textContent()).toContain('38% · 12')
    await card.screenshot({ path: resolve(shots, `headroom-usage-${name}-vi.png`) })
  }
}, 20000)
