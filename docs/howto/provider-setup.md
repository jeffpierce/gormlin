# Choose and connect a provider

On first launch, Gormlin asks which provider route to use and which starting
model to select. The same provider setup can be opened later from Admin. Choose
the account type you intend to use: a subscription-backed route and an API-key
route are separate options and may have different billing.

## Current provider routes

| Route | Account source |
| --- | --- |
| Claude subscription | Existing Claude Code sign-in; Gormlin reads the local sign-in credentials. |
| Claude API | Anthropic API key, entered during setup or found in the environment. |
| OpenAI Codex | A signed-in Codex app-server account. Sign in through Codex. |
| OpenAI API | OpenAI API key, entered during setup or found in the environment. |
| Gemini API | Google Gemini API key, entered during setup or found in the environment. |
| Ollama Cloud | Ollama API key, entered during setup or found in the environment. |
| Ollama Cloud (signed in) | Detected signed-in Ollama account. |
| Ollama (local) | A running local Ollama service at its configured endpoint. |

Anthropic is supported. A Claude subscription is not the Claude API route; an
OpenAI API key uses the OpenAI API route, not Codex subscription credits. Choose
the route matching the account you want to use. The model list comes from the
selected provider account. Provider usage and billing remain subject to that
provider's terms.

## Connect an API-key route

Select Claude API, OpenAI API, Gemini API, or Ollama Cloud. If Gormlin finds the
route's environment key, it can use that source; otherwise setup provides the
provider-specific key field and a link to the provider's key page. Continue to
model selection after the provider connection is observed. Do not paste a
subscription sign-in token into an API-key route.

## Connect a subscription or local route

- **Claude subscription:** install and sign in to Claude Code if it is not
  already available, then choose Claude subscription. Gormlin uses the local
  Claude Code sign-in source.
- **OpenAI Codex:** install and sign in to Codex, then choose OpenAI Codex.
  Gormlin connects through Codex app-server; an API key belongs on the separate
  OpenAI API route.
- **Ollama Cloud (signed in):** sign in with Ollama on this machine and choose
  the signed-in route. Alternatively select Ollama Cloud and provide an API
  key.
- **Ollama (local):** start Ollama locally, then choose the local route. This
  route sends to the configured local Ollama endpoint.

## Images models make

Models that can make images show them inline in the chat; click one to open it
full size, or use Download. Each route works differently:

- **OpenAI API:** off by default, per account. Turn on **Let models generate
  images** for the account in Admin → Providers. GPT-5.4 and newer models on
  that account can then use OpenAI's image generation tool (Gormlin pins
  `gpt-image-2`). OpenAI bills each image separately: about $0.006 (low),
  $0.053 (medium) or $0.211 (high) for a 1024×1024 image, plus the image
  model's prompt tokens, which OpenAI does not report, so Usage shows such
  turns as partially priced. While it is off, an **Images off** chip sits
  beside the composer's model chip (click it for Admin), and the model tells
  you "Image generation is off for this account — enable it in Admin →
  Providers." An earlier image goes back to OpenAI only for the same account
  and chat model; after a model switch the new model gets a text note about it.
- **Gemini API:** choose a Gemini image model (for example
  `gemini-3.1-flash-image`). It answers with images and takes no tools. Gemini
  3 image models draw interim "thought" images while they think; Gormlin skips
  those and keeps the final image, and sends that image back (with Google's
  signature) when you ask for an edit. Usage prices image tokens at the
  published image rate when Google's pricing table lists one.
- **OpenAI Codex:** images Codex generates in a turn appear in the chat after
  its image generation step, whether Codex sends the image inline or saves it
  to disk. If Gormlin cannot read a saved image, the row names the file.
- **Claude, Ollama and Gemini text models:** no built-in image output. The
  model uses an image-capable tool if one is offered in the chat (for example
  an MCP image server), and otherwise says it cannot and points to the routes
  above.

## Local embeddings

Onboarding also checks local memory embeddings. The current default is
`qwen3-embedding:0.6b` through Ollama; it is separate from the model used for
chat. If local Ollama is missing, setup can offer to install it and pull the
embedding model, with permission. If Ollama is already installed but the model
is missing, setup can offer to pull it. You can decline and continue onboarding;
local memory embeddings will not be ready until Ollama and the embedding model
are available. The same setup is available later from Admin.
