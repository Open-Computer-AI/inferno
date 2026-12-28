import { createInterface } from 'node:readline'
import { Readable } from 'node:stream'
import { open } from 'node:fs/promises'
import { resource, Notice } from './connect.mjs'

export async function imagePart(path) {
  const file = await open(path, 'r')
  try {
    const stat = await file.stat()
    if (!stat.isFile() || stat.size > 8 * 1024 * 1024)
      throw new Notice('Select a JPEG or PNG file under 8 MiB.')
    const bytes = await file.readFile()
    const header = bytes.subarray(0, 8).toString('hex')
    const format = header.startsWith('ffd8ff')
      ? 'jpeg'
      : header === '89504e470d0a1a0a'
        ? 'png'
        : null
    if (!format) throw new Notice('Unsupported file format. Use JPEG or PNG.')
    return {
      type: 'input_image',
      image_url: 'data:image/' + format + ';base64,' + bytes.toString('base64'),
    }
  } finally {
    await file.close()
  }
}

export async function session(token, request = fetch) {
  async function call(path, body) {
    const res = await request(resource + path, {
      headers: {
        Authorization: 'Bearer ' + token,
        ...(body && { 'Content-Type': 'application/json' }),
      },
      redirect: 'error',
      signal: AbortSignal.timeout(180000),
      ...(body && { method: 'POST', body: JSON.stringify(body) }),
    })
    if (!res.ok)
      throw new Notice(
        'OpenAI ' +
          path +
          ' returned HTTP ' +
          res.status +
          '. Check plan access and limits.',
      )
    return res
  }
  const catalog = await (await call('/models')).json()
  const models = (catalog.models ?? []).filter(
    (m) => m.visibility === 'list' && typeof m.slug === 'string' && m.slug,
  )
  if (!models.length)
    throw new Notice('Signed in. No models are listed for this account.')
  let history = []
  return {
    models,
    clear() {
      history = []
    },
    async ask(model, text, image, output) {
      if (!models.some((m) => m.slug === model))
        throw new Notice('Select a listed model.')
      const turn = {
        role: 'user',
        content: image ? [{ type: 'input_text', text }, image] : text,
      }
      const input = [...history, turn]
      const res = await call('/responses', {
        model,
        input,
        store: false,
        stream: true,
      })
      const stream = Readable.fromWeb(res.body)
      const lines = createInterface({ input: stream, crlfDelay: Infinity })
      let answer = ''
      try {
        for await (const line of lines) {
          if (!line.startsWith('data:')) continue
          const raw = line.slice(5).trim()
          if (raw === '[DONE]') break
          if (!raw) continue
          const event = JSON.parse(raw)
          if (event.type === 'response.output_text.delta') {
            output(event.delta)
            answer += event.delta
          }
          if (
            ['error', 'response.failed', 'response.incomplete'].includes(
              event.type,
            )
          )
            throw new Notice(
              'OpenAI returned ' + event.type + '. Turn discarded.',
            )
          if (event.type === 'response.completed') {
            if (!answer) throw new Notice('The model returned no text.')
            history = [...input, { role: 'assistant', content: answer }].slice(
              -12,
            )
            return answer
          }
        }
        throw new Notice('Stream ended before completion. Turn discarded.')
      } finally {
        lines.close()
        stream.destroy()
      }
    },
  }
}
