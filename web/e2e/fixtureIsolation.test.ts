import { expect, test } from 'bun:test'
import { Database } from 'bun:sqlite'
import { startDashboard, type Dashboard } from './harness'

test('parallel gateway fixtures own different ports and SQLite databases', async () => {
  const binary = process.env.PARITY_UI_BINARY
  const otherBinary = process.env.PARITY_OTHER_UI_BINARY ?? binary
  const results = await Promise.allSettled([
    startDashboard(0, { binary }),
    startDashboard(0, { binary: otherBinary }),
  ])
  const running = results.flatMap((result) => result.status === 'fulfilled' ? [result.value] : [])
  async function apiNames(fixture: Dashboard): Promise<string[]> {
    const response = await fixture.page.request.get(fixture.baseURL + '/api/keys')
    expect(response.ok()).toBe(true)
    const result = await response.json()
    const keys = Array.isArray(result) ? result : result.keys
    return keys.map((key: { name: string }) => key.name)
  }
  async function create(fixture: Dashboard, name: string) {
    const response = await fixture.page.request.post(fixture.baseURL + '/api/keys', { data: { name } })
    expect(response.ok()).toBe(true)
  }
  function dbNames(fixture: Dashboard): { name: string }[] {
    const db = new Database(fixture.sqlitePath, { readonly: true })
    try {
      return db.query<{ name: string }, []>('SELECT name FROM apiKeys').all()
    } finally {
      db.close()
    }
  }

  try {
    for (const result of results) if (result.status === 'rejected') throw result.reason
    const [first, second] = running
    expect(first.baseURL).not.toBe(second.baseURL)
    expect(first.sqlitePath).not.toBe(second.sqlitePath)
    await create(first, 'fixture-port-one')
    expect(await apiNames(second)).toEqual([])
    const occupied = Number(new URL(first.baseURL).port)
    await expect(startDashboard(occupied, { binary: otherBinary })).rejects.toThrow(/Fixture cannot bind/)
    await Promise.all([create(first, 'fixture-port-one-more'), create(second, 'fixture-port-two')])
    expect(await apiNames(second)).toEqual(['fixture-port-two'])
    expect((await apiNames(first)).sort()).toEqual(['fixture-port-one', 'fixture-port-one-more'])
    expect(dbNames(first).map(({ name }) => name).sort()).toEqual(['fixture-port-one', 'fixture-port-one-more'])
    expect(dbNames(second)).toEqual([{ name: 'fixture-port-two' }])
  } finally {
    await Promise.all(running.map((fixture) => fixture.stop()))
  }
}, 60_000)
