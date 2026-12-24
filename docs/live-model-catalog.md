# Live model catalog

New models and updated pricing, context limits and capabilities used to
require editing a provider config under
`internal/deps/atlas-models/internal/providers/configs/` and shipping a new
Atlas-Agent release. The live model catalog removes that coupling: a
validated catalog document is distributed independently of the binary and is
merged over the embedded catalog at startup, and configured providers are
asked directly which models they currently serve.

## Sources and precedence

Effective provider list, lowest to highest precedence:

1. **Embedded catalog** (floor): the provider JSON configs compiled into the
   binary. Providers and models only present here always survive.
2. **Upstream metadata** (`models.dev/api.json`): refreshed at startup with a
   local TTL cache and applied to the providers mapped in
   `modelcatalog.UpstreamSources`. It supplies context/output limits,
   `reasoning_options` effort levels, capabilities and new plan models with
   exact model-ID metadata. It never guesses metadata for an unknown ID.
3. **Remote curated catalog**: `catalog/catalog.json` from the repository,
   fetched over HTTPS with `If-None-Match` revalidation, cached locally and
   validated before use. It updates metadata of existing models, appends new
   models and can disable models with `disabled_models`.
4. **Local overrides**: `<global-data>/catalog/overrides.json`, the same
   document format, applied after the remote catalog. Air-gapped deployments
   and manual hot-fixes use this file.
5. **Live discovery**: provider `/models` endpoints and OAuth account model
   listings append models missing from the curated catalog, and hide curated
   models that successful provider listings have stopped reporting. They never
   overwrite curated metadata; a newly discovered model with no metadata in
   any source keeps conservative defaults.
6. **User config**: explicit `providers.<id>.models` entries in `atlasrc` /
   `atlas.json` keep their existing precedence.

A catalog document can never add providers, endpoints, credentials or API
types. Strict decoding rejects unknown fields, unknown provider IDs are
ignored during merge, and validation bounds document size, provider count,
model count, cost values and context limits. A document that fails validation
is discarded and the previous cache remains in use.

## Runtime behaviour

- **Remote sync**: release binaries (and any process with an explicit
  `--url` / `ATLAS_CATALOG_URL` / `options.catalog.url`) check the cached
  document's age on startup. A fresh cache (default 24 h) is used without a
  network request; a stale cache is revalidated with ETag. Offline or server
  errors fall back to the cached document, then the embedded catalog, and a
  recent failure suppresses retries for 10 minutes. Go test binaries never
  contact the network unless a URL is configured explicitly.
- **Upstream metadata**: on startup the client refreshes the provider subset
  of `https://models.dev/api.json` needed by `UpstreamSources` (cached in
  `<global-data>/catalog/upstream.json` for 24 h, ETag revalidated, stale
  cache used when offline). Models.dev `reasoning_options` are converted to
  `reasoning_levels` and a default effort; toggle-only reasoning stays without
  invented effort levels. This is how a new model such as
  `deepseek-v4.1-flash-1214` gets its exact 1M context, 384K output and
  `low/high/max` effort levels without a new release or sibling-model guess.
  Set `ATLAS_CATALOG_UPSTREAM_URL=off` (or disable the remote catalog) to opt
  out.
- **Live discovery**: configured known providers whose type has a model
  listing route (`openai`, `openai-compat`, `openrouter`, `anthropic`,
  `google`) are probed concurrently with a 5 s budget. The result is cached
  for 12 h per provider endpoint and credential fingerprint (the credential
  itself is hashed and never stored). Embedding, speech, moderation, image,
  video and rerank entries are filtered out. Newly found models keep
  conservative defaults (128K context, 16K output, no guessed capabilities or
  prices) until upstream or curated metadata names that exact model ID. Set
  `discover_models: false` on a provider or
  `options.catalog.disable_discovery` globally to opt out.
- **Removed models**: curated models that a provider's successful listing stops
  reporting are hidden automatically after two consecutive listings omit them.
  The decision is stored per provider endpoint and credential in
  `discovered.json`; a partial or failed listing, an empty listing and a
  fallback to the stale cache never count as evidence. A model is restored
  immediately when a later listing reports it again. Models the user declared
  explicitly and `disabled_models` entries are never touched by this automatic
  hiding. `atlas catalog status` reports hidden and pending counts, and
  `atlas catalog probe` includes `hidden`/`restored` in its report.
- **OAuth account providers**: signed-in subscription providers ask the
  account which models its plan includes, cached for 1 h per account and
  falling back to the current catalog on any failure. Copilot
  (`GET /models`), Antigravity (`fetchAvailableModels`), Claude
  (Anthropic `GET /v1/models` with the OAuth beta header), ChatGPT/Codex
  (`GET {base}/models?client_version=...` with the account id header), Grok
  (xAI `GET /models`) and Muse (Meta `GET /v1/models`) are covered. With
  discovery on, model IDs the account lists but the catalog does not know
  are synthesized with the same conservative defaults and recorded in the
  per-account allow-list, so a new plan model becomes selectable before the
  curated catalog catches up. Antigravity effort suffixes (`-low`,
  `-medium`, `-high`) are folded to the base model ID. Expired tokens of
  providers that may rotate refresh tokens are left to the normal refresh
  path; the catalog stays as it was until the token is usable.
- **Disabled models**: a `disabled_models` entry removes a model from the
  effective catalog (kill switch for a broken or withdrawn route) and live
  discovery will not re-add it while the entry is present.

## Configuration

```json
{
  "options": {
    "catalog": {
      "url": "https://example.com/catalog.json",
      "disable_remote": false,
      "ttl_hours": 24,
      "timeout_seconds": 8,
      "disable_discovery": false,
      "discovery_ttl_hours": 12
    }
  }
}
```

- `ATLAS_CATALOG_URL` overrides `options.catalog.url`; `off` (or `none`,
  `false`, `0`) disables the remote fetch even when a URL is configured.
- `ATLAS_CATALOG_UPSTREAM_URL` overrides the models.dev metadata URL; `off`
  disables the upstream refresh. Disabling the remote catalog also disables
  it unless this variable is set explicitly.
- `ATLAS_CATALOG_DISCOVER=off` disables live discovery.
- Cache files live in `<global-data>/catalog/`: `upstream.json`,
  `upstream.meta.json`, `remote.json`, `remote.meta.json`, `overrides.json`
  and `discovered.json` (which also holds the per-endpoint missing-model
  ledger).

## CLI

```sh
# Show active sources, cache revision, last error, discovered counts and
# models hidden as missing from provider listings
atlas catalog status [--json]

# Fetch and validate the remote catalog now (takes effect next start)
atlas catalog refresh [--url URL] [--timeout 15]

# Compare the effective catalog with the embedded catalog
atlas catalog diff [--json]

# Ask configured providers now which models they serve; the report also
# lists models hidden as missing and models restored by the listing
atlas catalog probe [provider...] [--json] [--save=false]

# Validate catalog documents
atlas catalog validate catalog/catalog.json

# Export the embedded (or --effective) catalog as a document
atlas catalog export [--out path] [--effective]

# Maintainers/CI: rebuild catalog/catalog.json from embedded configs +
# models.dev, leaving the file untouched when content is unchanged
atlas catalog sync [--out catalog/catalog.json] [--offline] [--timeout 45]
```

## Automation pipeline

`.github/workflows/catalog-sync.yml` runs daily, on manual dispatch and when
embedded provider configs or the catalog package change. It:

1. runs the model catalog tests;
2. merges the embedded provider catalogs with current metadata and newly
   launched chat models from models.dev for the one-to-one provider mappings
   in `modelcatalog.UpstreamSources`;
3. validates the snapshot and writes `catalog/catalog.json` only when the
   content changed (generated timestamps do not create empty commits).

Clients fetch that file from
`https://raw.githubusercontent.com/Omerfaruk-aydn/Atlas-Agent/main/catalog/catalog.json`.
Adding a model for a provider that is not covered by upstream discovery (for
example a new token-plan model) now means editing `catalog/catalog.json` or
dropping a document into `overrides.json` — no Go change and no application
release. Adding a brand-new provider config file under
`internal/deps/atlas-models/internal/providers/configs/` is picked up by the
embedded glob automatically; no registry or embed list edit is needed.
