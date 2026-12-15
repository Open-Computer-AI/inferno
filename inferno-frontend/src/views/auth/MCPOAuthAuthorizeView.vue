<template>
  <main class="mcp">
    <section aria-labelledby="mcp-title" :aria-busy="loading || submitting">
      <h1 id="mcp-title">{{ t('mcp.consentTitle') }}</h1>
      <p v-if="loading" role="status">{{ t('mcp.consentLoading') }}</p>
      <template v-else-if="error">
        <p role="alert">{{ error }}</p>
        <p>{{ t('mcp.consentRetryHint') }}</p>
      </template>
      <form v-else-if="consent" @submit.prevent="decide(true)">
        <p v-if="auth.user?.email">{{ t('mcp.signedInAs', { email: auth.user.email }) }}</p>
        <dl>
          <dt>{{ t('mcp.applicationName') }}</dt>
          <dd><bdi>{{ consent.client_name }}</bdi></dd>
          <dt>{{ t('mcp.returnAddress') }}</dt>
          <dd>{{ origin }}</dd>
          <dd class="uri">{{ consent.redirect_uri }}</dd>
        </dl>
        <h2>{{ t('mcp.access') }}</h2>
        <p>{{ t('mcp.details') }}</p>
        <p class="hint">{{ t('mcp.untrustedApplicationHint') }}</p>
        <footer>
          <Button data-testid="deny" :disabled="submitting" @click="decide(false)">{{ t('mcp.deny') }}</Button>
          <Button data-testid="approve" type="submit" variant="solid" :disabled="submitting">{{ t('mcp.approve') }}</Button>
        </footer>
      </form>
    </section>
  </main>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import { mcpAPI, type MCPAuthorization, type MCPConsent } from '@/api/mcp'
import Button from '@/components/common/Button.vue'
import { useAuthStore } from '@/stores/auth'

const { t } = useI18n()
const auth = useAuthStore()
const route = useRoute()
const loading = ref(false)
const submitting = ref(false)
const error = ref('')
const consent = ref<MCPConsent | null>(null)
const origin = computed(() => consent.value ? new URL(consent.value.redirect_uri).origin : '')
let generation = 0
let authorization: MCPAuthorization | null = null

function parseAuthorization(): MCPAuthorization | null {
  const required = ['response_type', 'client_id', 'redirect_uri', 'code_challenge', 'code_challenge_method', 'resource']
  const allowed = [...required, 'scope', 'state']
  const values: Record<string, string> = {}
  for (const [key, value] of Object.entries(route.query)) {
    if (typeof value !== 'string' || value.length > 4096) return null
    // ChatGPT supplies a language preference, not an authorization parameter.
    if (key === 'ui_locales') continue
    if (!allowed.includes(key)) return null
    values[key] = value
  }
  if (required.some(key => !values[key]) || values.response_type !== 'code' ||
      values.code_challenge_method !== 'S256' || !/^[A-Za-z0-9_-]{43}$/.test(values.code_challenge) ||
      (values.scope && values.scope !== 'mcp')) return null
  return values as unknown as MCPAuthorization
}

async function preview() {
  const current = ++generation
  consent.value = null
  authorization = null
  error.value = ''
  submitting.value = false
  loading.value = false
  const request = parseAuthorization()
  if (!request) {
    error.value = t('mcp.invalidRequest')
    return
  }
  loading.value = true
  try {
    const result = await mcpAPI.previewAuthorization(request)
    if (current !== generation) return
    const target = new URL(result.redirect_uri)
    if (result.client_id !== request.client_id || result.redirect_uri !== request.redirect_uri ||
        result.resource !== request.resource || result.scope !== 'mcp' || !result.client_name ||
        target.username || target.password || target.hash ||
        (target.protocol !== 'https:' && !(target.protocol === 'http:' && ['127.0.0.1', '[::1]', 'localhost'].includes(target.hostname)))) {
      error.value = t('mcp.invalidRequest')
      return
    }
    authorization = request
    consent.value = result
  } catch {
    if (current === generation) error.value = t('mcp.consentLoadFailed')
  } finally {
    if (current === generation) loading.value = false
  }
}

async function decide(approved: boolean) {
  if (submitting.value || !authorization || !consent.value) return
  const current = generation
  const request = authorization
  submitting.value = true
  try {
    const result = await mcpAPI.authorize(request, approved)
    if (current !== generation) return
    const expected = new URL(request.redirect_uri)
    const target = new URL(result.redirect_url)
    const query = target.searchParams
    const matches = target.origin === expected.origin && target.pathname === expected.pathname &&
      !target.username && !target.password && !target.hash &&
      ['state', 'code', 'error'].every(key => query.getAll(key).length <= 1) &&
      (query.get('state') ?? '') === (request.state ?? '') &&
      (approved ? query.get('code') && !query.has('error') : query.get('error') === 'access_denied' && !query.has('code'))
    for (const key of ['state', 'code', 'error', 'error_description']) {
      expected.searchParams.delete(key)
      query.delete(key)
    }
    expected.searchParams.sort()
    query.sort()
    if (!matches || query.toString() !== expected.searchParams.toString()) {
      error.value = t('mcp.invalidRedirect')
      return
    }
    window.location.assign(result.redirect_url)
  } catch {
    if (current === generation) error.value = t('mcp.consentSubmitFailed')
  }
}

watch(() => route.fullPath, preview, { immediate: true, flush: 'sync' })
onBeforeUnmount(() => { generation++ })
</script>

<style scoped>
.mcp { display: grid; min-height: 100dvh; place-items: center; padding: 20px; background: var(--background); color: var(--foreground); }
section { width: min(100%, 500px); min-width: 0; padding: clamp(18px, 4vw, 32px); border: 1px solid var(--border-subtle); background: var(--card); border-radius: var(--r-lg); overflow-wrap: anywhere; }
h1, h2, dd { font-weight: var(--fw-medium); }
h1 { font-size: var(--fs-xl); }
h2 { font-size: var(--fs-md); }
p, .uri, dt { font-size: var(--fs-sm); color: var(--muted-foreground); line-height: 1.55; }
p { margin-top: 6px; }
dl { margin: 20px 0; padding: 16px; border-radius: var(--r-md); background: var(--sidebar-accent); }
dd { margin: 3px 0 0; font-size: var(--fs-md); }
dd + dt, .hint { margin-top: 16px; }
.uri { font-weight: 400; }
.hint, [role="alert"] { color: var(--s2a-attn); }
footer { display: flex; flex-wrap: wrap; justify-content: flex-end; gap: 10px; margin-top: 24px; }
</style>
