import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import en from '../locales/en/admin/accounts'
import zh from '../locales/zh/admin/accounts'

// Every account status the backend can store must have a label: AccountStatusIndicator renders
// t(`admin.accounts.status.${status}`), so a missing key shows the raw key on the accounts page
// (seen live 12-02: "admin.accounts.status.disabled"). The list is read from the Go source, so a new status fails here.
const NOT_ACCOUNT_STATES = new Set(['unused', 'used']) // redeem-code states that share this Go block

function backendStatuses(): string[] {
  const go = readFileSync(resolve(__dirname, '../../../../backend/internal/domain/constants.go'), 'utf8')
  const block = go.slice(go.indexOf('// Status constants'), go.indexOf('// Role constants'))
  return [...block.matchAll(/Status\w+\s*=\s*"([a-z_]+)"/g)].map((m) => m[1]).filter((s) => !NOT_ACCOUNT_STATES.has(s))
}

describe('account status labels', () => {
  const statuses = backendStatuses()
  it('reads the backend status list', () => {
    expect(statuses).toEqual(expect.arrayContaining(['active', 'disabled', 'error']))
  })
  for (const [lang, messages] of [['en', en], ['zh', zh]] as const) {
    it(`${lang} has a label for every backend account status`, () => {
      const labels = (messages as { accounts: { status: Record<string, string> } }).accounts.status
      expect(statuses.filter((s) => typeof labels[s] !== 'string' || !labels[s])).toEqual([])
    })
  }
})
