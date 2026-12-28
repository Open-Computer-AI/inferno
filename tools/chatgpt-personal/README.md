# Inferno Personal

An interactive, single-user client for OpenAI's [Sign in with ChatGPT for open-source tools](https://developers.openai.com/siwc/token-sharing-open-source/). It runs locally and sends requests directly to OpenAI. It does not register an upstream in the shared Inferno gateway, run a relay, or alter existing account flows.

## Run

Use Node 22.18+ with npm. From this directory, run `npm ci --ignore-scripts`, then `npm start`. For optional local Mac speech playback after each completed answer, use `npm start -- --speak`. You can use macOS Dictation for input. These are separate input and output features. This tool has no native Quip or realtime audio access.

For the browser option, press v or run `npm start -- --voice`. This opens the fixed ChatGPT homepage in your default Mac browser. Check the current account and click Start Voice yourself. This mode never requests API access or a microphone permission for Inferno. ChatGPT handles any microphone prompt. If Voice is unavailable on that account, this option cannot enable it.

For the separate API option:

1. Type y and complete OpenAI's browser flow on the same computer within five minutes. Select your intended account the first time. If OpenAI requests verification you cannot complete, close the page and press Control+C. The tool cannot approve a challenge or change eligibility.
2. If you grant plan access, the tool lists visible models returned by OpenAI. Press Enter to stop without inference, or select a model by number. Free account access depends on OpenAI's decision.
3. Type a question, or enter /image and provide a PNG or JPEG path and question. The selected model must support images. Each prompt sends the last six successful turns including their images, using your plan allowance. /clear forgets local conversation history. /quit exits. To stop audio, use Control+C.

## Data and verification

The callback listens temporarily on IPv4 loopback. The tool keeps tokens and history in process memory. It requests the documented scopes including offline access but does not save or use refresh tokens. The ignored .local/registration.json file holds the installation ID. A new application ID is marked pending until the identity token has been verified. Afterwards the file stores the application ID and a digest of the verified identity. A callback alone does not establish model access. If exchange fails, start a fresh sign-in with the same account. The client reuses the registration and generates new authorization state. Never replay a callback. Exiting does not revoke the app grant. Manage connected apps in ChatGPT settings. Terminal scrollback can retain messages. Do not share callback URLs.

Run `npm test` for offline tests using a local callback and test issuer keys. They do not establish live access. See [registration](https://developers.openai.com/siwc/token-sharing-open-source/sign-in) and [models and inference](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference).
