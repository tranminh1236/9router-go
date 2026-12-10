import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { selectTypedModels } from './customModels'
import { getModelCaps } from './models'

describe('typed custom catalog rows', () => {
  for (const kind of ['systemone', 'tts', 'stt', 'embedding', 'image', 'imageToText']) {
    it(`keeps the ${kind} row across kind and provider-alias collisions`, () => {
      const catalog = [{ id: 'same', type: 'llm' }, { id: 'built-in', type: kind }]
      const chosen = { id: 'same', providerAlias: 'short', type: kind, caps: { vision: true } }
      const custom = [
        { id: 'same', providerAlias: 'short', type: 'llm' },
        chosen,
        { id: 'same', providerAlias: 'canonical', type: kind },
        { id: 'built-in', providerAlias: 'canonical', type: kind },
      ]
      assert.deepEqual(selectTypedModels(kind, catalog, custom, ['short', 'canonical']), [catalog[1], chosen])
    })
  }

  it('adds explicit flags and keeps inferred capabilities for unchecked flags', () => {
    const caps = getModelCaps('gpt-5', { caps: { vision: false, audioInput: true, reasoning: true } })
    assert.deepEqual(caps, { vision: true, audioInput: true, reasoning: true })
  })
})
