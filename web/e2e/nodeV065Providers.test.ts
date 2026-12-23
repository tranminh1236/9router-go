import { afterAll, beforeAll, expect, test } from 'bun:test'
import { expect as browserExpect } from '@playwright/test'
import { startDashboard, type Dashboard } from './harness'

let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(0, { language: 'default' })
}, 30_000)

afterAll(async () => {
  await app?.stop()
})

test('provider cards use readiness, catalog priority and name in Vietnamese and English', async () => {
  const { page, baseURL } = app
  const catalog = await page.request.get(baseURL + '/api/providers/catalog')
  const { sections } = await catalog.json()
  expect(sections.flatMap((section: { providers: { id: string, name: string }[] }) => section.providers)
    .find((p: { id: string }) => p.id === 'gemini')?.name).toBe('Gemini (AI Studio)')

  const providers = [
    { id: 'fixture-a', name: 'Alpha', priority: 0 },
    { id: 'fixture-b', name: 'Beta', priority: 1 },
    { id: 'fixture-z', name: 'Zulu', priority: 99, noAuth: true },
    { id: 'fixture-g', name: 'Gamma', priority: 1 },
    { id: 'fixture-active', name: 'Active Fixture', priority: 8 },
  ].map((p) => ({ ...p, alias: p.id, category: 'freeTier', serviceKinds: ['llm'] }))
  const connections = [
    { id: 'fixture-expired-row', provider: 'fixture-a', testStatus: 'expired' },
    { id: 'fixture-active-row', provider: 'fixture-active', testStatus: 'active' },
  ].map((c) => ({ ...c, name: c.id, authType: 'apikey', isActive: 1, priority: 1 }))
  await page.route('**/api/providers/catalog', (route) =>
    route.fulfill({ json: { sections: [{ providers }], noAuth: [], reservedPrefixes: [] } }))
  await page.route(/\/api\/connections$/, (route) => route.fulfill({ json: connections }))
  await page.goto(baseURL + '/dashboard/providers')

  const cards = page.getByRole('heading', { name: /^(Active Fixture|Alpha|Beta|Gamma|Zulu)$/, level: 3 })
  const assertOrder = () => browserExpect(cards).toHaveText(['Active Fixture', 'Zulu', 'Alpha', 'Beta', 'Gamma'])
  await assertOrder()
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await assertOrder()
  const tile = (name: string) => page.locator('[role="button"]').filter({
    has: page.getByRole('heading', { name, exact: true, level: 3 }),
  })
  await browserExpect(tile('Active Fixture')).toContainText('1 Connected')
  await browserExpect(tile('Alpha')).toContainText('1 Error')
  await browserExpect(tile('Zulu')).toContainText('Ready')
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  await assertOrder()
}, 30_000)

test('reduced transparency removes dashboard blur and the decorative grid', async () => {
  const { page } = app
  const cdp = await page.context().newCDPSession(page)
  await cdp.send('Emulation.setEmulatedMedia', {
    features: [{ name: 'prefers-reduced-transparency', value: 'reduce' }],
  })
  try {
    await browserExpect(page.locator('.dashboard-shell .dashboard-glass').first()).toHaveCSS('backdrop-filter', 'none')
    await browserExpect(page.locator('.dashboard-shell .landing-grid')).toHaveCSS('display', 'none')
  } finally {
    await cdp.send('Emulation.setEmulatedMedia', { features: [] })
    await cdp.detach()
  }
}, 30_000)
