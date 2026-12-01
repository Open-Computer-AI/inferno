// OC-482 item 4: every hard-coded platform button in the create dialog follows the console's platform list, and the
// dialog opens on a platform the console offers (Anthropic as upstream when it is offered).
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const src = readFileSync(resolve(__dirname, '../CreateAccountModal.vue'), 'utf8')

describe('CreateAccountModal: console platform list', () => {
  it('guards each platform button', () => {
    for (const p of ['anthropic', 'openai', 'gemini', 'antigravity', 'grok']) {
      expect(src).toContain(`v-if="isPlatformVisible('${p}')"\n            type="button"\n            @click="form.platform = '${p}'"`)
    }
  })
  it('opens on a platform the console offers', () => {
    expect(src).toMatch(/platform: defaultPlatform\(\),/)
    expect(src).toMatch(/form\.platform = defaultPlatform\(\)\n {2}form\.type = 'oauth'/)
    expect(src).toMatch(/isPlatformVisible\('anthropic'\) \? 'anthropic' : \(listPlatforms\(\)\[0\]\?\.id \?\? 'anthropic'\)/)
  })
})
