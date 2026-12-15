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

export const mcpAPI = {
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
