import { createInterface } from 'node:readline/promises'
import { execFile } from 'node:child_process'
import { stripVTControlCharacters } from 'node:util'
import { join } from 'node:path'
import { connect, Notice } from './connect.mjs'
import { imagePart, session } from './chat.mjs'

const clean = (s) =>
  stripVTControlCharacters(s).replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f]/g, '')
const speak = process.argv.includes('--speak')
function browser(url) {
  if (process.platform !== 'darwin') {
    console.log('Open this link on this computer:', url)
    return
  }
  return new Promise((resolve, reject) => {
    execFile('/usr/bin/open', [url], (err) =>
      err ? reject(new Notice('Could not open the browser.')) : resolve(),
    )
  })
}

async function main() {
  const rl = createInterface({ input: process.stdin, output: process.stdout })
  rl.on('SIGINT', () => process.exit(130))
  try {
    console.log(
      'Inferno Personal · Interactive ChatGPT plan access on this computer',
    )
    console.log(
      'V · Open ChatGPT in your browser for Voice. No account is linked to Inferno.',
    )
    console.log(
      'Y · Connect a plan for API use. OpenAI may require verification or an eligible workspace.',
    )
    const choice = process.argv.includes('--voice')
      ? 'v'
      : (
          await rl.question(
            'Voice [v] / Connect with ChatGPT [y] / Exit [Enter] ',
          )
        )
          .trim()
          .toLowerCase()
    if (choice === 'v') {
      console.log(
        'In ChatGPT, check the account and select Start Voice beside the dictation microphone.',
      )
      console.log(
        'The conversation stays in ChatGPT. Inferno receives no audio, messages or tokens.',
      )
      await browser('https://chatgpt.com/')
      return
    }
    if (choice !== 'y') return
    console.log(
      'If a permission is unavailable, cancel in the browser or press Ctrl+C here.',
    )
    console.log(
      'Selected images and prompts use your allowance. No inference runs until you send a message.',
    )
    const token = await connect(join(import.meta.dirname, '.local'), browser)
    const chat = await session(token)
    console.log('Plan permission verified. Available models:')
    chat.models.forEach((m, i) => console.log(i + 1, clean(m.slug)))
    const model =
      chat.models[
        Number(await rl.question('Choose a number, or Enter to exit: ')) - 1
      ]
    if (!model) return
    console.log(
      'Type or dictate. /image prompts for a file. /clear forgets local history. /quit exits.',
    )
    console.log(
      'The previous six turns, including attached images, accompany each request.',
    )
    while (true) {
      let text = (await rl.question('You > ')).trim()
      if (text === '/quit') return
      if (text === '/clear') {
        chat.clear()
        continue
      }
      let image
      if (text === '/image') {
        const path = (await rl.question('JPEG or PNG path: ')).trim()
        if (!path) continue
        image = await imagePart(path)
        text = (
          await rl.question('Prompt to send with this file (empty cancels): ')
        ).trim()
      }
      if (!text) continue
      const answer = await chat.ask(model.slug, text, image, (part) =>
        process.stdout.write(clean(part)),
      )
      console.log()
      if (speak && process.platform === 'darwin') {
        const child = execFile('/usr/bin/say', [], (err) => {
          if (err) console.error('Speech unavailable.')
        })
        child.stdin.on('error', () => {})
        child.stdin.end(clean(answer))
      }
    }
  } finally {
    rl.close()
  }
}
main().catch((err) => {
  console.error(
    err instanceof Notice
      ? err.message
      : 'Stopped. Check network, input file and local installation.',
  )
  process.exitCode = 1
})
