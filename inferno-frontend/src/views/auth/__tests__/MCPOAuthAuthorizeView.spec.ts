import { flushPromises, mount } from '@vue/test-utils'
import { reactive } from 'vue'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import MCPOAuthAuthorizeView from '../MCPOAuthAuthorizeView.vue'

const { get, post, assign, current } = vi.hoisted(() => ({
  get: vi.fn(), post: vi.fn(), assign: vi.fn(),
  current: { route: {} as { fullPath: string, query: Record<string, unknown> } }
}))
vi.mock('@/api/client', () => ({ apiClient: { get, post } }))
vi.mock('vue-router', () => ({ useRoute: () => current.route }))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ isAdmin: true, user: { email: 'local@example.test' } }) }))

const original = window.location
const request = {
  response_type: 'code', client_id: 'test', resource: 'https://inferno.example/api/v1/mcp',
  redirect_uri: 'https://client.example/cb?context=one', scope: 'mcp', state: 'abc+123',
  code_challenge_method: 'S256', code_challenge: 'a'.repeat(43)
}
const preview = { ...request, client_name: 'ChatGPT' }
const target = request.redirect_uri + '&code=test&state=abc%2B123'
const mounted: ReturnType<typeof mount>[] = []
async function render() {
  const wrapper = mount(MCPOAuthAuthorizeView)
  mounted.push(wrapper)
  await flushPromises()
  return wrapper
}

beforeEach(() => {
  vi.resetAllMocks()
  Object.defineProperty(window, 'location', { configurable: true, value: { ...original, assign } })
  current.route = reactive({ fullPath: '/oauth/mcp/authorize?first', query: { ...request, ui_locales: 'en-US' } })
  get.mockResolvedValue({ data: preview })
  post.mockResolvedValue({ data: { redirect_url: target } })
})
afterEach(() => {
  mounted.splice(0).forEach(wrapper => wrapper.unmount())
  Object.defineProperty(window, 'location', { configurable: true, value: original })
})

it('accepts ChatGPT locale metadata and grants only read access even for an administrator', async () => {
  const wrapper = await render()
  expect(get).toHaveBeenCalledWith('/user/mcp/authorize', { params: request })
  expect(wrapper.text()).toContain(request.redirect_uri)
  expect(post).not.toHaveBeenCalled()
  await wrapper.get('form').trigger('submit')
  await flushPromises()
  expect(post).toHaveBeenCalledWith('/user/mcp/authorize', {
    authorization: request, approved: true, scope: 'user', read_only: true
  })
  expect(assign).toHaveBeenCalledWith(target)
})

it('returns access_denied only to the registered callback', async () => {
  const denied = request.redirect_uri + '&error=access_denied&state=abc%2B123'
  post.mockResolvedValue({ data: { redirect_url: denied } })
  const wrapper = await render()
  await wrapper.get('[data-testid="deny"]').trigger('click')
  await flushPromises()
  expect(post.mock.calls[0][1].approved).toBe(false)
  expect(assign).toHaveBeenCalledWith(denied)
})

it.each([{ scope: 'admin' }, { state: ['a', 'b'] }, { unknown: '1' }, { code_challenge_method: 'plain' }])(
  'rejects ambiguous or unsupported input %j', async fields => {
    Object.assign(current.route.query, fields)
    const wrapper = await render()
    expect(wrapper.find('form').exists()).toBe(false)
    expect(get).not.toHaveBeenCalled()
  }
)
it('rejects a preview that changes the redirect destination', async () => {
  get.mockResolvedValue({ data: { ...preview, redirect_uri: 'https://different.example' } })
  const wrapper = await render()
  expect(wrapper.get('[role="alert"]').text()).toBe('mcp.invalidRequest')
  expect(post).not.toHaveBeenCalled()
})
it.each([target.replace('abc', 'abc2'), target.replace('context=one','context=two'),
  target + '&code=second', target.replace('client.example','other.example'), target + '#fragment'])(
  'does not follow a mismatched response %s', async redirect_url => {
    post.mockResolvedValue({ data: { redirect_url } })
    const wrapper = await render()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(assign).not.toHaveBeenCalled()
    expect(wrapper.get('[role="alert"]').text()).toBe('mcp.invalidRedirect')
  }
)
it('prevents duplicate approval and discards a stale redirect after navigation', async () => {
  let finish!: () => void
  post.mockImplementation(() => new Promise(resolve => { finish = () => resolve({ data: { redirect_url: target } }) }))
  const wrapper = await render()
  await wrapper.get('form').trigger('submit')
  await wrapper.get('form').trigger('submit')
  expect(post).toHaveBeenCalledTimes(1)
  current.route.fullPath = '/oauth/mcp/authorize?second'
  finish()
  await flushPromises()
  expect(assign).not.toHaveBeenCalled()
})
