// OC-482 item 4 (owner 12-01: keep GPT and Grok, hide the rest; nothing deleted). The server's athena_console_platforms
// list narrows the platforms the console offers for new accounts; the full catalog stays for existing rows.
import { afterEach, describe, expect, it } from 'vitest'
import {
  CONCRETE_PLATFORM_OPTIONS,
  defaultVisiblePlatform,
  isPlatformVisible,
  setVisiblePlatforms,
  visiblePlatformOptions
} from '@/constants/platforms'

afterEach(() => setVisiblePlatforms(null))

describe('athena console platforms', () => {
  it('unset offers every platform, as upstream', () => {
    setVisiblePlatforms(undefined)
    expect(visiblePlatformOptions().length).toBe(CONCRETE_PLATFORM_OPTIONS.length)
    expect(isPlatformVisible('anthropic')).toBe(true)
    expect(defaultVisiblePlatform()).toBe('anthropic')
  })

  it('a list keeps only those platforms, in catalog order, case and spaces ignored', () => {
    setVisiblePlatforms([' Grok', 'openai'])
    expect(visiblePlatformOptions().map(o => o.value)).toEqual(['openai', 'grok'])
    expect(isPlatformVisible('gemini')).toBe(false)
    expect(isPlatformVisible('anthropic')).toBe(false)
    expect(defaultVisiblePlatform()).toBe('openai')
  })

  it('the full catalog is untouched (existing rows keep their names)', () => {
    setVisiblePlatforms(['openai', 'grok'])
    expect(CONCRETE_PLATFORM_OPTIONS.length).toBe(12)
    expect(CONCRETE_PLATFORM_OPTIONS.find(o => o.value === 'gemini')?.label).toBe('Gemini')
  })

  it('an empty or unknown-only list never hides everything', () => {
    setVisiblePlatforms([])
    expect(visiblePlatformOptions().length).toBe(12)
    setVisiblePlatforms(['nope'])
    expect(visiblePlatformOptions().length).toBe(12)
  })
})
