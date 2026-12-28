import { apiClient } from './client'

export interface MCPAuthorization {
  response_type: string
  client_id: string
  redirect_uri: string
  scope?: string
  state?: string
  code_challenge: string
  code_challenge_method: string
  resource: string
}

export interface MCPConsent {
  client_id: string
  client_name: string
  redirect_uri: string
  resource: string
  scope: 'mcp'
}

export interface MCPGrant {
  id: string
  client_name: string
  created_at: string
  expires_at: string
  last_used_at: string | null
  revoked_at: string | null
  invalidated: boolean
  scope: 'user' | 'admin'
  read_only: boolean
}

export const mcpAPI = {
  async listGrants(): Promise<MCPGrant[]> {
    const { data } = await apiClient.get<MCPGrant[]>('/user/mcp/grants')
    return data
  },
  async connectionURL(): Promise<string> {
    const { data } = await apiClient.get<{ resource: string }>('/user/mcp/config')
    const url = new URL(data.resource)
    if (url.protocol !== 'https:' || url.username || url.password || url.search || url.hash ||
        url.pathname !== '/api/v1/mcp') throw new Error('Invalid MCP server address')
    return url.href
  },
  async previewAuthorization(authorization: MCPAuthorization): Promise<MCPConsent> {
    const { data } = await apiClient.get<MCPConsent>('/user/mcp/authorize', { params: { ...authorization } })
    return data
  },
  async authorize(authorization: MCPAuthorization, approved: boolean): Promise<{ redirect_url: string }> {
    const { data } = await apiClient.post<{ redirect_url: string }>('/user/mcp/authorize', {
      authorization, approved, scope: 'user', read_only: true
    })
    return data
  }
}
