# Multiple accounts per provider

A provider can hold several accounts: separate subscription sign-ins
(Antigravity, Copilot, ChatGPT, Claude, Kimi, MiniMax, ...) or several API
and plan keys. When the account in use runs out of quota, Atlas sends the
same request to the next account at once. The turn goes on without an
error, a retry delay or a model change.

## Adding accounts

Terminal:

```sh
atlas-agent login antigravity          # first account
atlas-agent login antigravity --add    # second, third, ...
atlas-agent login openai --add         # works for API and plan keys too
```

Desktop app: **Models → Providers**. A connected sign-in provider has an
**Add account** button, a connected key provider an **Add key** button. The
badge shows how many accounts are connected.

Signing in again with an account that is already saved updates that account
instead of adding a duplicate (matched by email, the same sign-in grant, or
the same key). Two accounts that share a project or workspace id, such as
two free Antigravity accounts, stay separate.

Under a connected provider the app lists each account with its email, its
plan tag (Free, Plus, Pro, Max, Ultra, Team, ...) and a **Main** tag on the
main account. Each other account has **Make main**, **Turn off** and
**Remove**.

## Accounts with different plans

Atlas asks each signed-in account which models its plan has (Antigravity
and Copilot). The provider lists every model at least one account may use,
so a free main account next to a Pro one still shows the Pro models.

- A request for a model goes only to the accounts whose plan has it. A
  Pro-only model is never sent to a free account.
- When every account that has the model is out, the turn does not stop. It
  goes on with the strongest model the other accounts have, in catalog
  order (for Antigravity: Gemini 4 Hydrogen, then Gemini 3.8 Flash, then
  GPT-OSS 120B). The conversation shows one line on that step, such as
  "Gemini 4 Carbon quota is used up on every account; continuing with
  Gemini 4 Hydrogen until it resets at 15:00".
- The selected model stays the session's model. Each new turn starts on it
  again, and it is used as soon as the quota of one of its accounts resets.
  While all of them wait, no request is sent to them.
- A short rate limit (seconds) does not move the turn to a weaker model;
  the next account or the normal retry handles it.
- Your configured `options.model_fallbacks` still apply to errors the plan
  fallback does not cover.

## The main account

The main account is the provider's first account. New sessions start on
it, and its quota is used first. **Make main** (or
`provider accounts <provider> --primary <slot>`) swaps it with the chosen
account: the earlier main account moves into the chosen account's slot and
stays connected for failover. Recorded quota waits move with the accounts.

Plan tags come from the sign-in: Antigravity's tier, ChatGPT's plan, Claude
Code's subscription. Keys and providers that report no plan have no tag.

Pictures made with `image_generate` or the design canvas use the same
accounts and move to the next one when an image quota runs out; see
[image-generation.md](image-generation.md).

## Seeing and managing accounts

```sh
atlas-agent provider accounts                    # every provider with accounts
atlas-agent provider accounts antigravity        # one provider
atlas-agent provider accounts antigravity --primary account-2 # make it the main account
atlas-agent provider accounts antigravity --reset            # try all again now
atlas-agent provider accounts antigravity --disable account-3
atlas-agent provider accounts antigravity --enable account-3
atlas-agent provider accounts antigravity --remove account-3
```

The list shows the order Atlas uses, which account answers now (`*`) and
which are waiting, with the reason and when they are tried again:

```
antigravity (sticky)
  * primary    sign-in  Pro        first@example.com                ready (first account)
    account-2  sign-in  Ultra      second@example.com               out of quota until Nov 29 15:00
    account-3  sign-in  Free       third@example.com                model not in plan until Nov 29 18:00 for gemini-4-carbon
```

Keys and tokens are never printed.

## When Atlas moves to the next account

| Provider answer | What happens |
|---|---|
| Quota or credits used up (429/402/403 with a quota message, `RESOURCE_EXHAUSTED`, `insufficient_quota`) | The account waits until the reset time the provider reports (`Retry-After`, `retryDelay`, `quotaResetDelay`, "try again in ..."), or one hour when it reports none. |
| Short rate limit (429 without a quota message) | The account waits the reported time, or 45 seconds. |
| Token expired or rejected (401) | The token is renewed and the request repeated on the same account; when renewal fails, the account waits 10 minutes. |
| The plan lacks the model (403/404 "not available", `model_not_supported`) | The account is skipped for that model only, for 6 hours. |
| Anything else (bad request, context too long, server error, network) | Nothing moves: the error is the same on every account, so the normal retry and model fallback handle it. |

A quota error that arrives as the first event of a stream is caught before
any text reaches the conversation. Once text has started streaming, the
answer is not swapped silently; the normal retry runs instead.

When every account is waiting and the provider has a plan fallback (see
above), the turn moves to it at once. Otherwise the account whose wait ends
first is still tried once, since quotas sometimes reset early. If it fails
too, the error goes to the configured model fallbacks
(`options.model_fallbacks`) as before.

Waits are saved in `account_state.json` in the data directory and shared by
every Atlas window and session, so a restart does not send a request to an
exhausted account.

## Strategy

```json
{
  "providers": {
    "antigravity": { "account_strategy": "round_robin" }
  }
}
```

- `sticky` (default): use one account until it runs out, then the next.
  New sessions start on the account that last worked. This keeps the
  provider's prompt cache warm.
- `round_robin`: each new session starts on the next account, spreading
  use evenly. A provider configured only with the older `api_keys` list
  keeps this behaviour.

## Config format

Accounts are stored next to the first account in the global config:

```json
{
  "providers": {
    "antigravity": {
      "oauth": { "...": "first account" },
      "accounts": {
        "account-2": { "label": "second@example.com", "oauth": { "...": "..." } },
        "account-3": { "api_key": "$SECOND_KEY", "disable": false }
      }
    }
  }
}
```

`api_key` values expand environment variables the same way the top-level
key does.

## Limits

- Switching accounts mid-conversation keeps the model the same. A
  provider that ties thinking signatures to one account could reject the
  earlier thinking of a conversation on the new account; this has not been
  seen with real accounts yet.
- Each account must be allowed to use the model. An account whose plan
  lacks it is left out for that model; one whose list Atlas could not read
  is tried and, if refused, skipped for that model for 6 hours.
- The plan fallback model is weaker than the selected one. Settings tuned
  for the selected model (temperature, max tokens, provider options) are
  not carried over; thinking and a reasoning level it supports are.
- Using several subscription accounts may be against a provider's terms.
  Atlas shows the account-risk notice on every sign-in.
