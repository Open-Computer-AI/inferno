import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { tmpdir } from 'node:os'
import { createHash } from 'node:crypto'
import { generateKeyPair, SignJWT } from 'jose'
import { connect, resource } from './connect.mjs'
import { session, imagePart } from './chat.mjs'

const { publicKey, privateKey } = await generateKeyPair('RS256')
async function temp(t) {
  const dir = await mkdtemp(join(tmpdir(), 'inferno-test-'))
  t.after(() => rm(dir, { recursive: true, force: true }))
  return dir
}
function fixture(dir, opts = {}) {
  let q
  async function browser(link) {
    const u = new URL(link)
    assert.equal(
      u.origin + u.pathname,
      'https://auth.openai.com/api/accounts/authorize',
    )
    q = u.searchParams
    assert.equal(
      q.get('client_id'),
      opts.again ? 'issued' : 'dynamic_agent_client',
    )
    assert.equal(
      q.get('agent_name_hint'),
      opts.again ? null : 'Inferno Personal',
    )
    assert.equal(q.get('resource'), resource)
    assert.match(q.get('ext_agent_host_id'), /^urn:uuid:/)
    const cb = new URL(q.get('redirect_uri'))
    assert.equal(cb.hostname, '127.0.0.1')
    assert.equal(cb.pathname, '/auth/callback')
    cb.searchParams.set('state', 'wrong')
    assert.equal((await fetch(cb)).status, 400)
    cb.searchParams.set('state', q.get('state'))
    if (opts.deny) cb.searchParams.set('error', 'access_denied')
    else cb.searchParams.set('code', 'test-code')
    if (!opts.again || opts.wrongClient)
      cb.searchParams.set('client_id', opts.wrongClient ? 'other' : 'issued')
    await fetch(cb)
  }
  async function request(url, { body, headers }) {
    assert.equal(headers['Content-Type'], 'application/x-www-form-urlencoded')
    assert.equal(body.get('grant_type'), 'authorization_code')
    assert.equal(body.get('resource'), resource)
    if (opts.failure) return Response.json(opts.failure, { status: 400 })
    assert.equal(url, 'https://auth.openai.com/api/accounts/oauth/token')
    assert.equal(body.get('code'), 'test-code')
    assert.equal(body.get('client_id'), 'issued')
    assert.equal(body.get('redirect_uri'), q.get('redirect_uri'))
    assert.equal(
      createHash('sha256')
        .update(body.get('code_verifier'))
        .digest('base64url'),
      q.get('code_challenge'),
    )
    const id_token = await new SignJWT({
      nonce: opts.badNonce ? 'other' : q.get('nonce'),
    })
      .setIssuer('https://auth.openai.com')
      .setSubject(opts.subject ?? 'alice')
      .setProtectedHeader({ alg: 'RS256' })
      .setAudience('issued')
      .setExpirationTime('1m')
      .sign(privateKey)
    return Response.json({
      id_token,
      scope: opts.identityOnly ? 'openid' : q.get('scope'),
      access_token: 'fake-access',
      refresh_token: 'fake-refresh',
    })
  }
  return connect(dir, browser, { request, jwks: publicKey, timeout: 2500 })
}

test('loopback sign-in binds PKCE, identity and returning registration without persisting tokens', async (t) => {
  const dir = await temp(t)
  assert.equal(await fixture(dir), 'fake-access')
  const file = join(dir, 'registration.json')
  const first = await readFile(file, 'utf8')
  assert.doesNotMatch(first, /fake-|alice|token/)
  assert.equal(await fixture(dir, { again: true }), 'fake-access')
  await assert.rejects(
    fixture(dir, { again: true, wrongClient: true }),
    /declined or invalid/,
  )
  await assert.rejects(
    fixture(dir, { again: true, subject: 'bob' }),
    /Account mismatch/,
  )
  assert.equal(await readFile(file, 'utf8'), first)
})
for (const [flag, pattern] of [
  ['deny', /declined/],
  ['badNonce', /Identity/],
  ['identityOnly', /not granted/],
]) {
  test(
    'stop on ' + flag,
    async (t) =>
      await assert.rejects(fixture(await temp(t), { [flag]: true }), pattern),
  )
}
test('timeout closes callback listener', async (t) => {
  let url
  await assert.rejects(
    connect(
      await temp(t),
      (link) => {
        url = new URL(link).searchParams.get('redirect_uri')
      },
      { timeout: 40 },
    ),
    /timed out/,
  )
  await assert.rejects(fetch(url))
})
test('catalog filters hidden models and blocks unlisted requests', async () => {
  const chat = await session('fixture', async (url) => {
    assert.equal(url, resource + '/models')
    return Response.json({
      models: [
        { slug: 'ok', visibility: 'list' },
        { slug: 'other', visibility: 'hide' },
      ],
    })
  })
  assert.equal(chat.models.length, 1)
  await assert.rejects(chat.ask('other', 'hello'), /listed/)
  await assert.rejects(
    session('fixture', async () => Response.json({ models: [] })),
    /No models/,
  )
})
test('image and text history, partial streams do not commit, clear resets', async (t) => {
  const path = join(await temp(t), 'pic.png')
  await writeFile(path, 'not an image')
  await assert.rejects(imagePart(path), /Unsupported/)
  await writeFile(path, Buffer.from('89504e470d0a1a0a', 'hex'))
  const image = await imagePart(path)
  const turns = []
  let terminal = 'response.completed'
  const chat = await session('fixture', async (url, opts) => {
    assert.equal(opts.headers.Authorization, 'Bearer fixture')
    if (url === resource + '/models')
      return Response.json({ models: [{ slug: 'ok', visibility: 'list' }] })
    assert.equal(url, resource + '/responses')
    const body = JSON.parse(opts.body)
    assert.equal(body.stream, true)
    assert.equal(body.store, false)
    turns.push(body.input)
    return new Response(
      'data: {"type":"response.output_text.delta","delta":"hello"}\r\n\r\ndata: ' +
        JSON.stringify({ type: terminal }) +
        '\n\n',
    )
  })
  let answer = ''
  await chat.ask('ok', 'picture', image, (s) => (answer += s))
  assert.equal(answer, 'hello')
  assert.equal(turns[0][0].content[1].image_url, image.image_url)
  for (terminal of [
    'response.failed',
    'response.incomplete',
    'error',
    'truncated',
  ]) {
    await assert.rejects(
      chat.ask('ok', 'oops', null, () => {}),
      /discarded/,
    )
    assert.equal(turns.at(-1).length, 3)
  }
  chat.clear()
  terminal = 'response.completed'
  await chat.ask('ok', 'new', null, () => {})
  assert.deepEqual(turns.at(-1), [{ role: 'user', content: 'new' }])
})

test('permission errors never fall back to a private API', async () => {
  let count = 0
  await assert.rejects(
    session('fixture', async (url, opts) => {
      count++
      assert.equal(url, resource + '/models')
      assert.equal(opts.redirect, 'error')
      return new Response('private upstream detail', { status: 403 })
    }),
    /^Error: OpenAI \/models returned HTTP 403\. Check plan access and limits\.$/,
  )
  assert.equal(count, 1)
})

test('HTTP 400 leaves only pending registration, fresh sign-in reuses it without leaking error text', async (t) => {
  const dir = await temp(t)
  const file = join(dir, 'registration.json')
  await assert.rejects(
    fixture(dir, {
      failure: { error: 'invalid_grant', error_description: 'test-code' },
    }),
    (e) =>
      e.message.includes('400, invalid_grant') &&
      !e.message.includes('test-code'),
  )
  const pending = JSON.parse(await readFile(file, 'utf8'))
  assert.deepEqual(Object.keys(pending).sort(), ['host', 'pending'])
  assert.equal(pending.pending, 'issued')
  await assert.rejects(
    fixture(dir, { again: true, wrongClient: true }),
    /declined or invalid/,
  )
  await assert.rejects(
    fixture(dir, {
      again: true,
      failure: { error: { code: 'secret', param: 'secret' } },
    }),
    /^Error: Sign-in exchange failed \(HTTP 400\)\.$/,
  )
  assert.equal(await fixture(dir, { again: true }), 'fake-access')
  const verified = JSON.parse(await readFile(file, 'utf8'))
  assert.equal(verified.host, pending.host)
  assert.ok(verified.identity)
  assert.equal(verified.pending, undefined)
})

test('voice handoff uses a fixed homepage and exits before any registration', async (t) => {
  const { execFile } = await import('node:child_process')
  const { promisify } = await import('node:util')
  const { copyFile, symlink, access } = await import('node:fs/promises')
  const dir = await temp(t)
  for (const f of ['cli.mjs', 'connect.mjs', 'chat.mjs'])
    await copyFile(join(import.meta.dirname, f), join(dir, f))
  await symlink(
    join(import.meta.dirname, 'node_modules'),
    join(dir, 'node_modules'),
  )
  // Stub only the system opener in this process, never start a browser from tests.
  const setup = `import cp from 'node:child_process';import{syncBuiltinESMExports}from 'node:module';cp.execFile=(cmd,args,cb)=>{console.log(JSON.stringify([cmd,...args]));cb(null)};syncBuiltinESMExports();globalThis.fetch=()=>{throw Error('unexpected network request')}`
  const { stdout } = await promisify(execFile)(
    process.execPath,
    [
      '--import',
      'data:text/javascript,' + encodeURIComponent(setup),
      'cli.mjs',
      '--voice',
    ],
    { cwd: dir, timeout: 5000 },
  )
  assert.match(stdout, /https:\/\/chatgpt\.com\//)
  assert.doesNotMatch(stdout, /auth\.openai|client_id|callback/)
  await assert.rejects(access(join(dir, '.local')), { code: 'ENOENT' })
})
