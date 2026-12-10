import { afterAll, beforeAll, expect, test } from 'bun:test'

import { startDashboard, type Dashboard } from './harness'

const SLOW = 20_000
let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(20572)
}, SLOW)

afterAll(async () => {
  await app?.stop()
})

for (const [kind, provider, id] of [
  ['stt', 'xai', 'grok-voice-transcribe-2.0'],
  ['stt', 'gemini', 'gemini-3.5-transcribe-live'],
]) {
  test(`${provider} lists ${id} under ${kind}`, async () => {
    const { page, baseURL } = app
    await page.goto(`${baseURL}/dashboard/media-providers/${kind}/${provider}`)
    await page.getByRole('heading', { name: `Models — ${kind.toUpperCase()}`, exact: true }).waitFor({ timeout: 8_000 })
    const model = page.getByText(id, { exact: true }).and(page.locator('code'))
    await model.first().waitFor({ timeout: 8_000 })
    expect(await model.count()).toBe(1)
  }, SLOW)
}

test('xAI speech example selects the routed Grok TTS model', async () => {
  const { page, baseURL } = app
  await page.goto(baseURL + '/dashboard/media-providers/tts/xai')
  const option = page.getByRole('option', { name: 'Grok Text to Speech', exact: true })
  const model = page.getByRole('combobox').filter({ has: option })
  await model.waitFor({ timeout: 8_000 })
  expect(await model.inputValue()).toBe('grok-tts')
  expect(await option.getAttribute('value')).toBe('grok-tts')
}, SLOW)
