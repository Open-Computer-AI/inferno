<template>
  <BaseDialog :show="true" :title="t('mcp.connections')" width="normal" @close="emit('close')">
    <div class="links">
      <p>{{ t('mcp.explanation') }}</p>
      <p v-if="failed" role="alert">{{ t('mcp.unavailable') }}</p>
      <template v-if="endpoint">
        <h3>{{ t('mcp.add') }}</h3>
        <div class="endpoint">
          <code dir="ltr">{{ endpoint }}</code>
          <Button @click="copyToClipboard(endpoint)">{{ t(copied ? 'mcp.copied' : 'mcp.copy') }}</Button>
        </div>
        <ol>
          <li>{{ t('mcp.stepOne') }}</li>
          <li>{{ t('mcp.stepTwo') }}</li>
          <li>{{ t('mcp.stepThree') }}</li>
        </ol>
        <p>{{ t('mcp.existing') }}</p>
        <a href="https://chatgpt.com/plugins" target="_blank" rel="noopener noreferrer">{{ t('mcp.open') }} ↗</a>
        <h3>{{ t('mcp.grants') }}</h3>
        <p v-if="!grants.length">{{ t('mcp.empty') }}</p>
        <article v-for="grant in grants" :key="grant.id">
          <strong>{{ t('mcp.' + status(grant)) }}</strong>
          <span>{{ t('mcp.created', { date: date(grant.created_at) }) }}</span>
          <span v-if="grant.last_used_at">{{ t('mcp.lastUsed', { date: date(grant.last_used_at) }) }}</span>
          <span v-if="!grant.revoked_at">{{ t('mcp.expires', { date: date(grant.expires_at) }) }}</span>
        </article>
        <p>{{ t('mcp.identity') }}</p>
      </template>
      <p v-if="loading" role="status">{{ t('mcp.loading') }}</p>
    </div>
    <template #footer>
      <Button :disabled="loading" @click="load">{{ t('mcp.refresh') }}</Button>
      <Button variant="solid" @click="emit('close')">{{ t('common.close') }}</Button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { onMounted, onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { mcpAPI, type MCPGrant } from '@/api/mcp'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Button from '@/components/common/Button.vue'
import { useClipboard } from '@/composables/useClipboard'

const emit = defineEmits<{ close: [] }>()
const { t, locale } = useI18n()
const { copied, copyToClipboard } = useClipboard()
const grants = ref<MCPGrant[]>([])
const endpoint = ref('')
const loading = ref(false)
const failed = ref(false)
const date = (value: string) => new Date(value).toLocaleString(locale.value)

function status(grant: MCPGrant) {
  if (grant.revoked_at) return 'revoked'
  if (grant.invalidated) return 'invalid'
  if (!(Date.parse(grant.expires_at) > Date.now())) return 'expired'
  return grant.last_used_at ? 'used' : 'approved'
}

async function load() {
  if (loading.value) return
  loading.value = true
  failed.value = false
  try {
    const [url, rows] = await Promise.all([mcpAPI.connectionURL(), mcpAPI.listGrants()])
    grants.value = rows.filter(row => row.scope === 'user' && row.read_only &&
      row.client_name.trim().toLowerCase() === 'chatgpt')
    endpoint.value = url
  } catch {
    failed.value = true
    endpoint.value = ''
    grants.value = []
  } finally {
    loading.value = false
  }
}

onMounted(() => {
  void load()
  window.addEventListener('focus', load)
})
onBeforeUnmount(() => window.removeEventListener('focus', load))
</script>

<style scoped>
.links { display: grid; gap: 12px; font-size: var(--fs-sm); line-height: 1.5; color: var(--foreground); }
.links p, article span { color: var(--muted-foreground); }
.links h3, strong, a { font-weight: var(--fw-medium); }
.links h3 { margin-top: 6px; font-size: var(--fs-md); }
.endpoint, article { border: 1px solid var(--border-subtle); border-radius: var(--r-md); padding: 12px; }
.endpoint { display: flex; align-items: center; gap: 12px; background: var(--sidebar-accent); }
code { overflow-wrap: anywhere; min-width: 0; flex: 1; font-size: var(--fs-xs); }
ol { list-style: decimal; padding-left: 20px; }
li + li { margin-top: 6px; }
a { justify-self: start; text-decoration: underline; text-underline-offset: 3px; }
article { display: grid; gap: 3px; }
[role="alert"] { color: var(--s2a-attn); }
</style>
