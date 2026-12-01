// OC-482 item 4: every platform button in the create dialog follows the console's platform list, a row of buttons
// disappears when none of its platforms is offered, and the dialog opens on a platform the console offers.
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'

const src = readFileSync(resolve(__dirname, '../CreateAccountModal.vue'), 'utf8')
const PLATFORMS = ['anthropic', 'openai', 'gemini', 'antigravity', 'grok', 'kimi', 'zhipu', 'deepseek', 'minimax',
  'opencode_go', 'command_code', 'cline']

describe('CreateAccountModal: console platform list', () => {
  it('guards each of the 12 platform buttons', () => {
    for (const p of PLATFORMS) {
      // OpenCode's button calls selectOpenCodeGoPlatform() with no argument; every other button names its platform.
      const click = p === 'opencode_go' ? 'selectOpenCodeGoPlatform\\(\\)' : `[^"]*'${p}'`
      expect(src, p).toMatch(new RegExp(`<button\\s+v-if="isPlatformVisible\\('${p}'\\)"\\s+type="button"\\s+@click="${click}`))
    }
  })
  it('hides a whole row when none of its platforms is offered', () => {
    expect(src).toContain(`v-if="${"['anthropic', 'openai', 'gemini', 'antigravity', 'grok'].some(isPlatformVisible)"}"`)
    expect(src).toContain(`v-if="${"['kimi', 'zhipu', 'deepseek', 'minimax', 'opencode_go', 'command_code', 'cline'].some(isPlatformVisible)"}"`)
  })
  it('opens on a platform the console offers', () => {
    expect(src).toMatch(/platform: defaultVisiblePlatform\(\) as AccountPlatform,/)
    expect(src).toMatch(/form\.platform = defaultVisiblePlatform\(\)\n {2}form\.type = 'oauth'/)
  })
})
