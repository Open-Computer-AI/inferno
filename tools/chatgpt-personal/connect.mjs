import { createHash, randomBytes, randomUUID } from 'node:crypto'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { mkdir, readFile, rename, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { createRemoteJWKSet, jwtVerify } from 'jose'

const issuer = 'https://auth.openai.com'
export const resource = 'https://api.openai.com/v1'
const keys = createRemoteJWKSet(new URL(issuer + '/.well-known/jwks.json'))
const permission = 'chatgpt.tokens.use.direct'
const random = () => randomBytes(32).toString('base64url')

export class Notice extends Error {}
const digest = (value) => createHash('sha256').update(value).digest('base64url')

// One installation, one registration. Never persist a bearer or refresh token.
async function installation(dir) {
  await mkdir(dir, { recursive: true, mode: 0o700 })
  const file = join(dir, 'registration.json')
  try {
    await writeFile(
      file,
      JSON.stringify({ host: 'urn:uuid:' + randomUUID() }),
      { flag: 'wx', mode: 0o600 },
    )
  } catch (err) {
    if (err.code !== 'EEXIST') throw err
  }
  const saved = JSON.parse(await readFile(file, 'utf8'))
  if (
    !/^urn:uuid:[a-f0-9-]{36}$/.test(saved.host) ||
    Boolean(saved.client) !== Boolean(saved.identity) ||
    (saved.pending !== undefined &&
      (saved.client || !validClient(saved.pending)))
  )
    throw new Notice('Invalid local registration.')
  return { saved, file }
}

function validClient(id) {
  return (
    typeof id === 'string' &&
    /^[a-zA-Z0-9_-]{1,160}$/.test(id) &&
    id !== 'dynamic_agent_client'
  )
}

async function save(file, registration) {
  const temp = file + '.' + random()
  await writeFile(temp, JSON.stringify(registration), {
    flag: 'wx',
    mode: 0o600,
  })
  await rename(temp, file)
}

// Provider descriptions may contain identifying data. Only report known error labels.
async function exchangeFailure(res) {
  const body = await res.json().catch(() => null)
  const known = [
    'invalid_grant',
    'invalid_client',
    'invalid_request',
    'invalid_scope',
    'invalid_target',
    'access_denied',
    'unauthorized_client',
    'unsupported_grant_type',
    'server_error',
    'temporarily_unavailable',
    'invalid_resource',
    'invalid_code_verifier',
    'invalid_redirect_uri',
    'invalid_authorization_code',
    'expired_token',
    'invalid_code',
  ]
  const code = [
    body?.error?.code,
    body?.error,
    body?.code,
    body?.error?.type,
  ].find((key) => known.includes(key))
  const field = [
    'code',
    'code_verifier',
    'redirect_uri',
    'grant_type',
    'client_id',
    'resource',
    'scope',
  ].find((k) => k === body?.error?.param)
  const detail = ['HTTP ' + res.status, code, field].filter(Boolean).join(', ')
  const hint =
    code === 'invalid_grant'
      ? ' Start a fresh sign-in with this registration.'
      : ''
  return new Notice('Sign-in exchange failed (' + detail + ').' + hint)
}

async function authorize(saved, open, timeout) {
  const registered = saved.client ?? saved.pending
  const state = random(),
    nonce = random(),
    verifier = random()
  const server = createServer()
  server.listen(0, '127.0.0.1')
  let timer
  try {
    await once(server, 'listening')
    const host = '127.0.0.1:' + server.address().port
    const redirect_uri = 'http://' + host + '/auth/callback'
    const url = new URL(issuer + '/api/accounts/authorize')
    url.search = new URLSearchParams({
      ...(registered
        ? { client_id: registered }
        : {
            client_id: 'dynamic_agent_client',
            agent_name_hint: 'Inferno Personal',
          }),
      ext_agent_host_id: saved.host,
      response_type: 'code',
      redirect_uri,
      resource,
      scope:
        'openid profile email offline_access resource.invoke ' + permission,
      state,
      nonce,
      code_challenge_method: 'S256',
      code_challenge: digest(verifier),
    })
    return await new Promise((resolve, reject) => {
      timer = setTimeout(
        () => reject(new Notice('Sign-in timed out. No session started.')),
        timeout,
      )
      let done = false
      server.on('request', (req, res) => {
        res.setHeader('Cache-Control', 'no-store')
        res.setHeader('Referrer-Policy', 'no-referrer')
        res.setHeader('Content-Type', 'text/plain; charset=utf-8')
        const q = new URLSearchParams(req.url.slice(req.url.indexOf('?') + 1))
        if (
          done ||
          req.method !== 'GET' ||
          req.headers.host !== host ||
          !req.url.startsWith('/auth/callback?') ||
          q.get('state') !== state ||
          ['state', 'code', 'client_id', 'error'].some(
            (k) => q.getAll(k).length > 1,
          )
        ) {
          res.writeHead(400).end('Invalid callback.')
          return
        }
        done = true
        const client_id = q.get('client_id') ?? registered
        if (
          q.has('error') ||
          !q.get('code') ||
          !validClient(client_id) ||
          (registered && client_id !== registered)
        ) {
          res.writeHead(400).end('Sign-in stopped. Return to Inferno.')
          reject(
            new Notice(
              'Authorization declined or invalid. No session started.',
            ),
          )
          return
        }
        res.end(
          'Callback received. Return to Inferno to check account access.',
          () => {
            resolve({
              nonce,
              client_id,
              redirect_uri,
              code: q.get('code'),
              code_verifier: verifier,
            })
          },
        )
      })
      Promise.resolve(open(url.href)).catch(reject)
    })
  } finally {
    clearTimeout(timer)
    server.close()
    server.closeAllConnections()
  }
}

export async function connect(
  dir,
  open,
  { request = fetch, jwks = keys, timeout = 300000 } = {},
) {
  const { saved, file } = await installation(dir)
  const { nonce, ...grant } = await authorize(saved, open, timeout)
  // Pending is only an OAuth registration. It never grants access or proves identity.
  if (!saved.client && !saved.pending) {
    await save(file, { host: saved.host, pending: grant.client_id })
  }
  const res = await request(issuer + '/api/accounts/oauth/token', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/x-www-form-urlencoded',
      Accept: 'application/json',
    },
    redirect: 'error',
    signal: AbortSignal.timeout(20000),
    body: new URLSearchParams({
      ...grant,
      grant_type: 'authorization_code',
      resource,
    }),
  })
  if (!res.ok) throw await exchangeFailure(res)
  const data = await res.json()
  const { payload } = await jwtVerify(data.id_token, jwks, {
    issuer,
    audience: grant.client_id,
    algorithms: ['RS256'],
    requiredClaims: ['exp', 'sub', 'nonce'],
  }).catch(() => {
    throw new Notice('OpenAI identity could not be verified.')
  })
  if (
    payload.nonce !== nonce ||
    !payload.sub ||
    (payload.azp && payload.azp !== grant.client_id)
  )
    throw new Notice('Identity does not match the sign-in attempt.')
  const identity = digest(
    JSON.stringify([issuer, grant.client_id, payload.sub]),
  )
  if (saved.identity && saved.identity !== identity)
    throw new Notice('Account mismatch.')
  if (!saved.client) {
    await save(file, { host: saved.host, client: grant.client_id, identity })
  }
  if (!data.access_token || !data.scope?.split(/\s+/).includes(permission))
    throw new Notice(
      'Signed in, but ChatGPT plan usage was not granted. Stopping.',
    )
  return data.access_token
}
