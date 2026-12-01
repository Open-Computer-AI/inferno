import { shallowRef } from 'vue'
import type { AccountPlatform, GroupPlatform } from '@/types'

export interface PlatformOption<T extends string = string> {
  value: T
  label: string
}

/**
 * Concrete upstream platforms supported by accounts and request routing.
 * Keep platform selectors derived from this catalog so newly added providers
 * do not silently disappear from list filters.
 */
export const CONCRETE_PLATFORM_OPTIONS = [
  { value: 'anthropic', label: 'Anthropic' },
  { value: 'openai', label: 'OpenAI' },
  { value: 'gemini', label: 'Gemini' },
  { value: 'antigravity', label: 'Antigravity' },
  { value: 'grok', label: 'Grok' },
  { value: 'kimi', label: 'Kimi' },
  { value: 'zhipu', label: 'Zhipu GLM' },
  { value: 'deepseek', label: 'DeepSeek' },
  { value: 'minimax', label: 'MiniMax' },
  { value: 'opencode_go', label: 'OpenCode' },
  { value: 'command_code', label: 'Command Code' },
  { value: 'cline', label: 'Cline' }
] as const satisfies readonly PlatformOption<AccountPlatform>[]

/** Platforms that can own a group. */
export const GROUP_PLATFORM_OPTIONS = [
  ...CONCRETE_PLATFORM_OPTIONS,
  { value: 'composite', label: 'Composite' }
] as const satisfies readonly PlatformOption<GroupPlatform>[]

// OC-482 item 4 (owner 12-01: keep GPT and Grok, hide the rest; nothing deleted). The server's public setting
// athena_console_platforms (env ATHENA_CONSOLE_PLATFORMS) lists the platforms the console offers for NEW accounts.
// Unset, empty or unknown-only = every platform, as upstream. The catalog above is never narrowed, so existing rows
// of a hidden platform keep their names everywhere.
const KNOWN_PLATFORMS = new Set<string>(CONCRETE_PLATFORM_OPTIONS.map(o => o.value))
const visiblePlatforms = shallowRef<ReadonlySet<string> | null>(null)

export function setVisiblePlatforms(ids?: readonly string[] | null): void {
  const keep = (ids ?? []).map(id => String(id).trim().toLowerCase()).filter(id => KNOWN_PLATFORMS.has(id))
  visiblePlatforms.value = keep.length ? new Set(keep) : null
}

export function isPlatformVisible(id: string): boolean {
  const visible = visiblePlatforms.value
  return visible === null || visible.has(id)
}

export function visiblePlatformOptions() {
  return CONCRETE_PLATFORM_OPTIONS.filter(o => isPlatformVisible(o.value))
}

/** The platform a new-account form starts on: Anthropic as upstream when offered, else the first offered one. */
export function defaultVisiblePlatform(): AccountPlatform {
  return isPlatformVisible('anthropic') ? 'anthropic' : (visiblePlatformOptions()[0]?.value ?? 'anthropic')
}
