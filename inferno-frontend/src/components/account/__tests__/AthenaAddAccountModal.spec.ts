import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import { defineComponent } from 'vue'
import AthenaAddAccountModal from '../AthenaAddAccountModal.vue'

const { startMock, statusMock } = vi.hoisted(() => ({ startMock: vi.fn(), statusMock: vi.fn() }))
vi.mock('@/api/admin', () => ({ adminAPI: { accounts: { athenaAddStart: startMock, athenaAddStatus: statusMock } } }))
vi.mock('vue-i18n', async () => {
  const actual = await vi.importActual<typeof import('vue-i18n')>('vue-i18n')
  return { ...actual, useI18n: () => ({ t: (key: string) => key }) }
})

vi.mock('@/composables/useStepUp', () => ({
  useStepUp: () => ({ run: (fn: () => unknown) => fn() }),
  isStepUpCancelled: (e: { code?: string }) => e?.code === 'STEP_UP_CANCELLED',
  isStepUpBlocked: () => false,
  stepUpBlockReason: () => ''
}))

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: { show: { type: Boolean, default: false } },
  template: '<div v-if="show"><slot /><slot name="footer" /></div>'
})

const open = (suggested = 'a10') =>
  mount(AthenaAddAccountModal, {
    props: { show: true, suggested, pollMs: 50 },
    global: { stubs: { BaseDialog: BaseDialogStub, TotpStepUpDialog: true } }
  })

describe('OC-482 AthenaAddAccountModal: add a voice account by device sign-in', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    startMock.mockReset()
    statusMock.mockReset()
  })
  afterEach(() => vi.useRealTimers())

  it('starts with the suggested name and refuses names that are not aN', async () => {
    const w = open('a10')
    expect((w.get('[data-testid="athena-add-name"]').element as HTMLInputElement).value).toBe('a10')
    await w.get('[data-testid="athena-add-name"]').setValue('../a1')
    expect(w.get('[data-testid="athena-add-start"]').attributes('disabled')).toBeDefined()
    await w.get('[data-testid="athena-add-start"]').trigger('click')
    expect(startMock).not.toHaveBeenCalled()
  })

  it('shows the link and code while waiting, emits added at the end, then stops polling', async () => {
    startMock.mockResolvedValue({ name: 'a10', state: 'starting' })
    statusMock
      .mockResolvedValueOnce({
        name: 'a10',
        state: 'waiting_for_sign_in',
        verification_url: 'https://auth.openai.com/codex/device',
        user_code: 'ABCD-12345'
      })
      .mockResolvedValueOnce({ name: 'a10', state: 'added' })
    const w = open()
    await w.get('[data-testid="athena-add-start"]').trigger('click')
    await flushPromises()
    expect(startMock).toHaveBeenCalledWith('a10')
    await vi.advanceTimersByTimeAsync(60)
    await flushPromises()
    expect(w.get('[data-testid="athena-add-code"]').text()).toBe('ABCD-12345')
    expect(w.get('[data-testid="athena-add-link"]').attributes('href')).toBe('https://auth.openai.com/codex/device')
    await vi.advanceTimersByTimeAsync(60)
    await flushPromises()
    expect(w.emitted('added')).toEqual([['a10']])
    expect(w.find('[data-testid="athena-add-code"]').exists()).toBe(false)
    await vi.advanceTimersByTimeAsync(500)
    expect(statusMock).toHaveBeenCalledTimes(2)
  })

  it('a dismissed step-up prompt is a silent no-op', async () => {
    startMock.mockRejectedValue({ code: 'STEP_UP_CANCELLED' })
    const w = open()
    await w.get('[data-testid="athena-add-start"]').trigger('click')
    await flushPromises()
    expect(w.find('[data-testid="athena-add-error"]').exists()).toBe(false)
    expect(w.find('[data-testid="athena-add-status"]').exists()).toBe(false)
  })

  it('stops polling when the relay no longer knows the add (404), keeps polling on a blip (502)', async () => {
    startMock.mockResolvedValue({ name: 'a10', state: 'starting' })
    statusMock
      .mockRejectedValueOnce({ response: { status: 502, data: { message: 'relay blip' } } })
      .mockRejectedValueOnce({ response: { status: 404, data: { message: 'no add for this name since the relay started' } } })
    const w = open()
    await w.get('[data-testid="athena-add-start"]').trigger('click')
    await flushPromises()
    await vi.advanceTimersByTimeAsync(60)
    await flushPromises()
    expect(statusMock).toHaveBeenCalledTimes(1)
    await vi.advanceTimersByTimeAsync(60)
    await flushPromises()
    expect(statusMock).toHaveBeenCalledTimes(2)
    await vi.advanceTimersByTimeAsync(500)
    expect(statusMock).toHaveBeenCalledTimes(2)
    expect(w.text()).toContain('admin.accounts.athenaAdd.failed')
  })

  it('shows the server reason when the start is refused', async () => {
    startMock.mockRejectedValue({ response: { data: { message: 'another add is running' } } })
    const w = open()
    await w.get('[data-testid="athena-add-start"]').trigger('click')
    await flushPromises()
    expect(w.get('[data-testid="athena-add-error"]').text()).toBe('another add is running')
  })
})

describe('OC-625 AthenaAddAccountModal in reauth mode: sign an existing account in again', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    startMock.mockReset()
    statusMock.mockReset()
  })
  afterEach(() => vi.useRealTimers())

  const openReauth = (name = 'a9') =>
    mount(AthenaAddAccountModal, {
      props: { show: true, suggested: name, pollMs: 50, reauth: true },
      global: { stubs: { BaseDialog: BaseDialogStub, TotpStepUpDialog: true } }
    })

  it('fixes the name, starts with the reauth flag and shows the code', async () => {
    startMock.mockResolvedValue({ name: 'a9', state: 'starting', mode: 'reauth' })
    statusMock.mockResolvedValue({
      name: 'a9', state: 'waiting_for_sign_in', mode: 'reauth',
      verification_url: 'https://auth.example.test/codex/device', user_code: 'WXYZ-98765'
    })
    const w = openReauth()
    const input = w.get('[data-testid="athena-add-name"]')
    expect((input.element as HTMLInputElement).value).toBe('a9')
    expect(input.attributes('readonly')).toBeDefined()
    await w.get('[data-testid="athena-add-start"]').trigger('click')
    await flushPromises()
    expect(startMock).toHaveBeenCalledWith('a9', true)
    await vi.advanceTimersByTimeAsync(60)
    await flushPromises()
    expect(w.get('[data-testid="athena-add-code"]').text()).toBe('WXYZ-98765')
    expect(w.text()).toContain('admin.accounts.athenaAdd.reauthOpen')
  })

  it('says re-authorized when it ends and tells the page to reload', async () => {
    startMock.mockResolvedValue({ name: 'a9', state: 'starting', mode: 'reauth' })
    statusMock.mockResolvedValue({ name: 'a9', state: 'added', mode: 'reauth' })
    const w = openReauth()
    await w.get('[data-testid="athena-add-start"]').trigger('click')
    await flushPromises()
    await vi.advanceTimersByTimeAsync(60)
    await flushPromises()
    expect(w.text()).toContain('admin.accounts.athenaAdd.reauthDone')
    expect(w.emitted('added')?.[0]).toEqual(['a9'])
  })
})
