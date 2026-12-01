# Image generation

Atlas makes pictures with the image model of a subscription you are already
signed in to. No image API key is needed.

| Provider | Model | Sign in |
|---|---|---|
| ChatGPT (Plus, Pro, Team, ...) | ChatGPT's image tool | `atlas-agent login chatgpt` |
| Antigravity (Google AI Pro / Ultra) | `gemini-3.1-flash-image` | `atlas-agent login antigravity` |
| Grok (SuperGrok / X Premium) | Grok Imagine (`grok-imagine-image-quality`, then `grok-imagine-image-2.0`, then `grok-imagine-image`) | `atlas-agent login supergrok` |

ChatGPT is tried first, then Antigravity, then Grok. To use only one, set
`ATLAS_IMAGE_PROVIDER` to `chatgpt`, `antigravity` or `grok`, or ask for
that provider in the request.

xAI does not document that a SuperGrok sign-in may call its image API;
community tools use it that way, and access depends on the account, plan,
region and xAI's rollout. An account that is refused is skipped like one
whose plan lacks the model. Grok's paid `XAI_API_KEY` is never used for
pictures. Grok edits one reference picture; with several, only the first is
sent to it.

## Asking for a picture

Ask in plain words: "draw a cozy cabin at night as a watercolor", "make a
16:9 banner for the release with the text 'Atlas 1.0'", "turn this photo
into a night scene". The agent uses the `image_generate` tool:

| Input | Meaning |
|---|---|
| `prompt` | The full description: subject, setting, style, light, composition, mood. Words that must appear go in quotes. |
| `aspect` | `1:1` (default), `4:3`, `3:4`, `16:9`, `9:16`. |
| `quality` | `low`, `medium` (default), `high`. |
| `text` | The picture contains words (posters, logos, labels). |
| `references` | Up to 4 image files to edit or to stay consistent with. |
| `count` | 1 to 4 variants. Each one uses quota. |
| `path` | Where to save it in the project. Default: `.atlas/images/<name>-<time>.png`. |
| `overwrite` | Replace an existing file. Without it a free name is used. |
| `provider` | `auto` (default), `chatgpt`, `antigravity` or `grok`. |

The picture is saved in the project and shown in the conversation: inline
in the desktop app (click to enlarge, the folder button shows the file),
and as the saved path in the terminal. The agent also sees the picture, so
it can check it and make it again when it misses the request.

For app screens, websites and design systems use the design canvas
(`design_canvas`); its `image` action draws pictures inside a design with
the same accounts.

## Several accounts

Every signed-in account of a provider is used (see
[multiple-accounts.md](multiple-accounts.md)). When an account's image
quota is used up, it is rate-limited or its plan has no image model, the
next account is asked at once, then the next provider. The account waits
in `account_state.json` until its quota resets, under its own image
entry, so an exhausted image quota does not stop chat on that account.

A prompt the provider refuses (safety, a bad request) is not retried on
other accounts of that provider, since every account would refuse it the
same way; the next provider is tried.

When no account is left, the result says which accounts wait and until
when.

## Limits

- Using a subscription's image tool outside its own app may be against the
  provider's terms.
- Reference images are at most 20 MB each.
- The picture handed to the model is shrunk when it is over 2 MB; the saved
  file is the original.
