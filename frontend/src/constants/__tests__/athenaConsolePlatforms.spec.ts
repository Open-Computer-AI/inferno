// OC-482 item 4 (owner 12-01: keep GPT and Grok, hide the rest; nothing deleted). The server's athena_console_platforms
// list narrows what every platform chooser offers; lookups for existing rows still see every platform.
import { afterEach, describe, expect, it } from 'vitest'
import { CONCRETE_PLATFORM_OPTIONS, GROUP_PLATFORM_OPTIONS } from '@/constants/platforms'
import {
  getPlatformSpec,
  isPlatformVisible,
  listPlatformIds,
  platformDisplayName,
  setVisiblePlatforms
} from '@/constants/platformCatalog'

afterEach(() => setVisiblePlatforms(null))

describe('athena console platforms', () => {
  it('unset lists every platform, as upstream', () => {
    setVisiblePlatforms(null)
    expect(listPlatformIds().length).toBe(13)
    expect(isPlatformVisible('anthropic')).toBe(true)
  })

  it('a list keeps only those platforms in every chooser, in catalog order', () => {
    setVisiblePlatforms(['grok', 'openai'])
    expect(listPlatformIds()).toEqual(['openai', 'grok'])
    expect(CONCRETE_PLATFORM_OPTIONS.map(o => o.value)).toEqual(['openai', 'grok'])
    expect(GROUP_PLATFORM_OPTIONS.map(o => o.value)).toEqual(['openai', 'grok', 'composite'])
    expect(isPlatformVisible('gemini')).toBe(false)
  })

  it('existing rows of a hidden platform keep their name and spec', () => {
    setVisiblePlatforms(['openai', 'grok'])
    expect(getPlatformSpec('anthropic')?.display_name).toBe('Anthropic')
    expect(platformDisplayName('gemini')).toBe('Gemini')
  })

  it('an empty or unknown-only list never hides everything', () => {
    setVisiblePlatforms([])
    expect(listPlatformIds().length).toBe(13)
    setVisiblePlatforms(['nope'])
    expect(listPlatformIds().length).toBe(13)
  })
})
