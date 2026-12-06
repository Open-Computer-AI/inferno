import { beforeEach, describe, expect, it, vi } from 'vitest'
import { mount } from '@vue/test-utils'
import AccountActionMenu from '../AccountActionMenu.vue'
import type { Account } from '@/types'

vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

// OC-625: a row mirrored from the Athena token service re-authorizes by sign-in code through the token service, and
// never offers the upstream actions that would make this install a second holder of its sign-in.
const account = (extra: Record<string, unknown> = {}) =>
  ({
    id: 7, name: 'a9', platform: 'openai', type: 'oauth', proxy_id: null, concurrency: 4, priority: 50,
    status: 'active', error_message: null, last_used_at: null, expires_at: null, auto_pause_on_expired: false,
    created_at: '2026-01-01T00:00:00Z', updated_at: '2026-01-01T00:00:00Z', schedulable: true, rate_limited_at: null,
    rate_limit_reset_at: null, overload_until: null, temp_unschedulable_until: null, temp_unschedulable_reason: null,
    session_window_start: null, session_window_end: null, session_window_status: null, extra
  }) as unknown as Account

const text = () => document.body.textContent ?? ''
let reauth = false
const open = (a: Account) =>
  mount(AccountActionMenu, {
    props: { show: true, account: a, position: { top: 10, left: 10 }, athenaReauth: reauth },
    attachTo: document.body
  })
const setReauth = (on: boolean) => {
  reauth = on
}

describe('OC-625 AccountActionMenu: re-authorize a mirrored voice account', () => {
  beforeEach(() => {
    document.body.innerHTML = ''
  })

  it('switch off: the upstream menu is unchanged, even on a mirrored row', () => {
    setReauth(false)
    const w = open(account({ athena_slot: 'a9' }))
    expect(text()).toContain('admin.accounts.reAuthorize')
    expect(text()).toContain('admin.accounts.refreshToken')
    expect(text()).toContain('admin.accounts.testConnection')
    expect(text()).not.toContain('athenaAdd.reauthMenu')
    w.unmount()
  })

  it('switch on, mirrored row: only the sign-in-code item; upstream credential items hidden', async () => {
    setReauth(true)
    const w = open(account({ athena_slot: 'a9' }))
    expect(text()).toContain('admin.accounts.athenaAdd.reauthMenu')
    expect(text()).not.toContain('admin.accounts.reAuthorize')
    expect(text()).not.toContain('admin.accounts.refreshToken')
    expect(text()).not.toContain('admin.accounts.testConnection')
    ;(document.body.querySelector('[data-testid="athena-reauth"]') as HTMLElement).click()
    await w.vm.$nextTick()
    expect(w.emitted('athena-reauth')?.[0]?.[0]).toMatchObject({ name: 'a9' })
    w.unmount()
  })

  it('a revoked account says it needs a sign-in', () => {
    setReauth(true)
    const w = open(account({ athena_slot: 'a9', athena_needs_sign_in: true }))
    expect(text()).toContain('admin.accounts.athenaAdd.reauthMenuNeeded')
    w.unmount()
  })

  it('switch on, a normal (not mirrored) row keeps the upstream items', () => {
    setReauth(true)
    const w = open(account({}))
    expect(text()).toContain('admin.accounts.reAuthorize')
    expect(text()).not.toContain('athenaAdd.reauthMenu')
    w.unmount()
  })
})
