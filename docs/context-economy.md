# Context economy

Long sessions spend most of their tokens re-sending what the model already
saw: old file reads, command logs and screenshots go out again with every
step until the window is 80% full. These settings cut that cost for every
provider (API keys, coding plans and OAuth subscriptions alike) without
taking information away from the model. All live under `options.harness`
and are on by default.

| Setting | Default | Effect |
| --- | --- | --- |
| `observation_masking` | `true` | Tool results older than the most recent ones keep their first lines and any error lines; the rest becomes a marker naming the call, so the model can repeat it. Large string arguments of finished `write`, `edit`, `multiedit` and `lsp_replace_symbol` calls (file bodies, replaced text) are replaced by a note that the text is on disk, since the file already holds it; a failed change keeps its arguments so it can be retried. Sub-agent reports, user answers, plans, memory and loaded skill files are never masked. Stored history is untouched. |
| `observation_keep_recent` | `10` | Recent tool results and change calls always sent in full. The masked region grows in batches of this size, so the cached prompt prefix stays identical between batches. |
| `screenshot_keep` | `2` | Recent screenshots sent as images. Older ones become a text marker, in batches of four. A capture identical to one still in the request is replaced by a note that nothing changed. |
| `adaptive_reasoning` | `true` | After two successful read-only steps in a row, the next request uses one reasoning level less (high to medium, for example). The first edit, failure or new instruction restores the configured level. Skipped on Anthropic, Bedrock and Claude adapters, where changing the thinking setting discards the prompt cache, and on pay-per-token Antigravity, where the level is part of the routed model name. |
| `reasoning_masking` | `true` | Old reasoning text goes out as a short marker once it is older than the masked tool results (both boundaries move in the same step, so the cache breaks once). Only where the provider replays reasoning as unsigned text: Antigravity Gemini models, OpenAI-compatible endpoints (Kimi, DeepSeek, GLM and others), OpenRouter and Vercel non-Claude models. Signatures stay; Anthropic and Claude thinking is never changed, through any gateway. |
| `screenshot_downscale` | `true` | Screenshots still sent as images inside the already masked part of the history go as a 768 px copy (JPEG or PNG, whichever is smaller), marked as not suitable for aiming. The newest capture is never reduced. |
| `cache_report` | `true` | Each main-loop request is fingerprinted (tools, system prompt, every message, without cache markers). A step whose prefix differs from the previous one records a `cache_break` trace event naming the reason (`tools_changed`, `system_changed`, `history_rewritten`, `history_shortened`, `model_changed`) and the bytes that lost their cache; a tool change names the tool and what changed (`tools +name`, `-name`, `order at name`, `name description`, `name schema`); a read that drops to zero with an unchanged prefix is recorded as `provider_cache_miss`. `atlas eval trace` ends with the turn's cache read ratio and break counts. |
| `context_epochs` | `true` | Replaces batch masking. The history only grows at its end until the part after the last condensation passes about 18K tokens (25K on providers with explicit cache breakpoints, such as Anthropic). Then every step except the most recent ones is condensed at once into a record (the recent steps that fit in half the threshold stay whole, between 2 and 8 of them): user messages stay verbatim, notes and calls keep their order with each call's outcome and `call_id`, a call repeated with the same arguments is listed once with its count and latest outcome, successful file changes are summed up per file (`index.html: edit ×14, write ×1`), and reasoning, file bodies and tool output are left out. Records are append-only: each condensation adds a record of its own and leaves the earlier ones byte for byte, so only the new record and the steps after it are written to the cache. In the steps a condensation keeps whole, except the two most recent, results of 8 KB or more keep their start and error lines; the condensation rewrites those steps anyway, so this costs no cache. A condensation must remove at least 40% of the history and comes at most every 15 steps, unless the tail is three times over budget. The `recall` tool returns any condensed or reduced output whole from the stored session. The model's own calls and thinking leave the request only with a condensation, as measured: a file body replaced by a note inside the model's own write call was imitated (the note came back as an edit's `old_string` and as placeholder text in the file), and leaving long Claude thinking out once its step was answered made the model plan again from scratch, 60K to 104K output tokens on five steps in a row. |
| `stable_tool_array` | `true` | With deferred schemas, every allowed tool is advertised from the first step of a turn, the ones not loaded yet with a short schema: the names of their required arguments, without types or instructions. The list is chosen once per session and kept across turns and condensations while its prompt cache is warm (an hour with Anthropic's one-hour cache, otherwise five minutes); changing it would rewrite the whole cached prefix, which measured sessions did at each new turn and condensation, 57K to 106K tokens each time. The list keeps its order and members too: a palette rebuilt in another order (MCP tools reloading) leaves it as it was, a tool that joins later runs with every guard but is not advertised until the list is chosen again, and one that leaves is dropped. A listed tool's short schema carries its one-line hint as its description, so the `deferred_tools` index only groups the names by category. `tool_search` returns the loaded tools' full instructions, schema and governing protocol (browser, desktop, or the routing section for `tool_pipeline`, `workflow` and the design tools) in its result instead of changing the list. Those routing sections, and the browser and desktop protocols, join the system prompt only while their tool is listed in full. `tool_pipeline` writes the browser request out once: a workflow step's `target` keeps every field and type, its `verify` and a saved flow's steps refer to it, and calls are still checked against the full request type. A raw step's `when`, `if_failed`, `on_error` and `retry_on` point to the same fields of a workflow step instead of repeating their rules. `bash` is advertised without its commit and pull request procedure until a request in the session mentions git, commit, push, a pull request, merge, rebase or a branch; the rule to commit only when asked stays, and the switch happens at most once per session. The browser schema names its actions once (in the description) and keeps the completion contract's field rules in the browser reference. A test (`TestStablePrefixStaysWithinBudget`) bounds the tool array, system messages, index and the two largest schemas of a browser task's first request. `workflow`, whose schema is the largest (about 6K tokens) and which measured turns called once in 80 to 147 steps, is no longer loaded for every task beyond a direct answer; it stays loaded while operations are pending. |
| `batching_hint` | `true` | After three steps in a row that each made one read-only call (view, grep, glob, ls, recall...), or four with one browser call each, the next request ends with a one-line hint to send independent calls together, or known browser actions as one `batch`. At most once per streak and every 12 steps; it sits after the cache breakpoints and is not stored. |
| `polish_limit` | `true` | Once the plan is complete and every check passes, only 8 more edits count as progress; the agent is reminded at 8 and 16 edits and the turn ends at 24. When 40 steps pass without any plan item changing status, the agent is asked once to bring the plan up to date. Nothing happens while an item is open or a check fails. |
| `rewrite_guard` | `true` | A `write` that would regenerate an existing file of 12 KB or more while keeping at least 60% of its lines is refused once with the size of the real change, asking for `edit` or `multiedit`. Writing the same file again within 15 minutes goes through. |

Two further savings need no setting:

- With deferred tool schemas (the default), an MCP server's instructions are
  sent only once one of its tools is loaded, instead of on every request.
- Large skill libraries share a fixed description budget in the always-sent
  skill list; each skill's full text stays in its file.

Fewer steps, which saves more than any trimming because every step resends
the whole request:

- The browser tool has a `batch` action: up to ten ordinary browser calls in
  one tool call (navigate, console, eval, screenshot...). Every step still goes
  through hooks, permissions and the secret filter; the batch stops at the
  first failure, and several screenshots come back as one labeled contact
  sheet. In the measured build session most of the 199 browser calls were
  fixed `navigate, cdp, console, eval, screenshot` and `eval, screenshot`
  runs.
- `write` takes `append: true`, and the prompt asks for large new files to be
  written in parts. A reply cut off at the output limit discards its call;
  such a turn now also resumes on its own, at most three times.
- The built-in `explore` sub-agent answers read-only "where is X / how does Y
  work" questions on the cheap model (the `explore` role, else the session's
  small model) in its own context and returns only the conclusion with
  file:line references. A separate session also sidesteps Gemini's rule that
  one turn cannot switch models.

Antigravity requests carry a `sessionId` that stays the same for the whole
conversation, as the Antigravity client sends it, so requests keep landing
where their implicit prompt cache is. The backend shows no sign of accepting
explicit `cachedContent` caches, so none are created.

The automatic model router (see `model-router.md`) is also on by default:
read-only steps run on the small model and every change goes back to the
strong one.

## Keeping the prompt cache

Every reduction above changes the history only where one boundary moves:
tool results, change-call arguments, old reasoning and reduced screenshots
are all masked up to the same message, which advances every
`observation_keep_recent` results (or every four screenshots). The first live
measurement showed why this matters: with each reduction on its own schedule,
and every new screenshot shrinking the previous one, the cache broke on 18
of 112 steps. On Anthropic a change anywhere in the history leaves only the
system prompt and tools cached, so each break wrote the whole history again.

The fourth Anthropic cache breakpoint (after tools, system prompt and the last
message) sits on the tool result that ends the masked region. In the step the
region grows, the previous anchor is kept once, so its prefix is read from the
cache and only the history after it is written again.

A running turn sends all results of a step as one tool message; storage
keeps one message per result. History reloaded at the start of a turn joins
consecutive results back into one message, so a step with several calls has
the shape it was cached with. In measured Haiku sessions the probe flagged
this at the start of six turns in a row (`tool:tool-result parts 2->1`);
Anthropic joins the two shapes into the same user turn, so the cache was
read in full there, but a provider that maps messages one to one would have
written the history again.

The model router prices a move to its fast model by what that model must
write again: its whole last request within five minutes of it, then the
stable prefix while the one-hour cache keeps it, and everything after that.
Each model's cache is separate, so the strong model's steps leave the fast
model's prefix where it was.

### Epochs instead of batches

Batch masking still rewrote an older message every ten tool results. On
providers without explicit breakpoints (OpenAI, xAI, Gemini) the cache is
one prefix, so each rewrite re-sent the whole history: a measured Grok 4.7
turn had 35 such rewrites and 12 more from tool schemas loaded mid-turn,
while the history grew to 170K tokens because reasoning, call arguments and
small results were never reduced (reasoning alone was 525K characters).

With `context_epochs` the history is append-only between condensations, and
each condensation is the one planned rewrite. Where condensations happen is a
pure function of the messages: a scan over the step starts decides, for every
past request, whether it condensed, so later requests reproduce the same
record byte for byte. The tool list is rebuilt at the same moment, so tools
loaded since the last condensation get their full schemas when the cache is
being written anyway. The record carries the history's stable cache
breakpoint.

On Anthropic and Claude subscriptions the breakpoints on the tool list and
the system prompt are cached for an hour instead of five minutes. A step that
generates for longer than five minutes (a measured 86K-token write took six
minutes), or a pause between turns, otherwise lets the whole prefix expire: two
such steps in one Haiku turn wrote 159K tokens with nothing read from the
cache. An hour costs twice the base input price to write instead of 1.25
times, once per hour for a prefix read on every step; the session cost counts
it at that price. Set `ATLAS_AGENT_DISABLE_ANTHROPIC_LONG_CACHE=true` to keep
five minutes. Gateways that speak the Anthropic protocol keep the default.

The cache report separates real breaks from `dynamic_tail`: runtime context
(work state, outcomes, budget) appended after the cached history and replaced
every step by design.

## Where the tokens go

Measured on one 44-minute build session (104 model calls), the last request
was about 290K tokens: 31% the model's own file writes and edits, 26% opaque
thought signatures that Gemini requires on every function call of a turn,
16% system prompt plus tool schemas, 9% tool results and the rest text.
Masking tool results alone would have saved little there, which is why change
calls are masked too. The router and adaptive reasoning stay off for Gemini
and Antigravity, whose thought signatures cannot move between models or
thinking settings.

The word "pencere" alone no longer preloads the desktop tool: in a request
about building or game windows it sent the computer schema, the desktop
pipeline and the desktop protocol, about 30K tokens of a 79K first request.
An action on a window ("pencereyi kapat") still loads it.
