import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { flushPromises, mount } from '@vue/test-utils'
import ChatGPTConnections from '../ChatGPTConnections.vue'
const { get, copy } = vi.hoisted(() => ({ get: vi.fn(), copy: vi.fn() }))
vi.mock('@/api/client', () => ({ apiClient: { get } }))
vi.mock('@/composables/useClipboard', () => ({ useClipboard: () => ({ copied: false, copyToClipboard: copy }) }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key, locale: { value: 'en' } }) }))
const url = 'https://inferno.example/api/v1/mcp'
const row = { id: 'a', client_name: 'ChatGPT', scope: 'user', read_only: true,
  created_at: '2026-01-01', expires_at: '2099-01-01', last_used_at: '2026-01-02' }
let wrapper: ReturnType<typeof mount>
async function render(rows: unknown[], resource = url) {
  get.mockImplementation((path: string) => Promise.resolve({ data: path === '/user/mcp/config' ? { resource } : rows }))
  wrapper = mount(ChatGPTConnections, {global: {stubs:{BaseDialog:{template:'<div><slot/><slot name="footer"/></div>'}}}})
  await flushPromises()
}
beforeEach(() => vi.resetAllMocks())
afterEach(() => wrapper.unmount())
it('lists only personal read grants and opens the plugin directory without credentials', async () => {
  await render([row, { ...row, id: 'b', scope: 'admin' }, { ...row, id: 'c', read_only: false },
    { ...row, id: 'd', client_name: 'other' }])
  expect(get).toHaveBeenCalledWith('/user/mcp/grants')
  expect(wrapper.findAll('article')).toHaveLength(1)
  expect(wrapper.text()).toContain('mcp.used')
  expect(wrapper.get('a').attributes('href')).toBe('https://chatgpt.com/plugins')
  await wrapper.get('.endpoint button').trigger('click')
  expect(copy).toHaveBeenCalledWith(url)
})
it('recognizes first use on return from ChatGPT', async () => {
  const rows = [{ ...row, last_used_at: '' }]
  await render(rows)
  expect(wrapper.text()).toContain('mcp.approved')
  rows[0] = row
  window.dispatchEvent(new Event('focus'))
  await flushPromises()
  expect(wrapper.text()).toContain('mcp.used')
})
it('shows invalid, expired and revoked grants separately', async () => {
  await render([{...row,invalidated:true},{...row,id:'b',expires_at:'2001-01-01'},{...row,id:'c',revoked_at:'2026-01-03'}])
  for (const k of ['invalid','expired','revoked']) expect(wrapper.text()).toContain('mcp.' + k)
  expect(wrapper.text()).not.toContain('mcp.used')
})
it('supports first-time setup and clears stale status on failure', async () => {
  await render([])
  expect(wrapper.text()).toContain('mcp.empty')
  get.mockRejectedValueOnce(new Error('offline'))
  window.dispatchEvent(new Event('focus'))
  await flushPromises()
  expect(wrapper.get('[role="alert"]').text()).toContain('mcp.unavailable')
  expect(wrapper.find('code').exists()).toBe(false)
})
it.each(['http://inferno.example/api/v1/mcp','https://example.com/api/v1/mcp?key=secret','https://user@example.com/api/v1/mcp'])('does not offer an invalid server URL %s', async resource => {
  await render([row],resource)
  expect(wrapper.find('code').exists()).toBe(false)
  expect(wrapper.find('a').exists()).toBe(false)
})
