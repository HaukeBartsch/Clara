# AI Assistant — Design

**Project:** CLARA — Clinical Logbook for Automated Research Assistance (REDCap API Replacement)\
**Implements:** `Requirements/AI_Assistant_Requirements.md`\
**Created:** 2026-10-16

## 1. Shape

One page, one endpoint, two hand-written MCP halves. The browser holds the model; the PHP layer
holds the tools and every permission decision. No Go changes, no migrations, no new runtime.

```
browser (is_admin session)                      server
┌─────────────────────────────┐      JSON-RPC   ┌──────────────────────┐      ┌────────────┐
│ assistant.js  ── WebLLM     │ ── POST /mcp ─→ │ Mcp\Server → Tools   │ ───→ │ ApiClient  │→ Go API
│ mcp-client.js ── d3 charts  │ ←── result ──── │   ├ Stats (PHP)      │      │ DataApi    │
│ confirm dialog (writes)     │                 │   └ mode gate        │      └────────────┘
└─────────────────────────────┘                 └──────────────────────┘
```

> **Key constraints** — a summary for quick orientation; the cited IDs and sections are normative.
>
> - **The browser holds the model; PHP holds the tools and every permission decision.** The assistant needs no Go change, no migration, and no new runtime (§1).
> - **Writes are gated twice** — the server-side mode gate and the confirmation dialog — and neither replaces the API's own permission checks (REQ-AI-006, REQ-AI-007).
> - **Model files are not in the repository.** `web/assets/models/` is git-ignored and filled by `tools/fetch_assistant_model.sh` (§7).

## 2. MCP endpoint (`web/app/Mcp/Server.php`)

`POST /mcp`, route row `'guard' => 'admin'`, `'region' => 'mcp'`: the router's CSRF check runs
before the controller (REQ-UI-005), and the Accept split delivers the request to
`AssistantController::data()`, which hands the raw body to `Mcp\Server::handle()`.

* Body read from `php://input`, capped at 256 KiB; malformed JSON answers JSON-RPC `-32701`/`-32600`.
* Methods: `initialize` (answers protocolVersion `2025-03-26`, `serverInfo{name:"clara"}`,
  `tools:{}` capability), `notifications/initialized` (no response content), `ping`,
  `tools/list`, `tools/call` (REQ-AI-004, REQ-AI-005). Unknown methods answer `-32601`.
* A tool result is `{content:[{type:"text",…}], structuredContent:{…}, isError:bool}` — the text
  half is what the model reads; `structuredContent` carries the display hints of §6. Tool failures
  are results with `isError:true`, never JSON-RPC errors, so the model can see and re-plan (REQ-AI-012).
* The endpoint keeps no state: each call is one complete request/response (REQ-AI-005); the chat
  history lives in the browser only.

## 3. Tool registry (`web/app/Mcp/Tools.php`)

Each tool: `name`, `description` (written to steer a small tool-calling model), `inputSchema`
(JSON Schema draft-07 subset), `mode` ∈ read|write. The dispatcher checks the session's write flag
before executing any `write` tool (REQ-AI-006) and returns an `isError` result naming the mode —
the UI hides nothing to achieve this; the check is the rule. With `ASSISTANT_ALLOW_WRITE=0`
(REQ-CFG-046, REQ-AI-017) the dispatcher refuses every `write` tool before it looks at the session
flag, with the code `writes_disabled`, and `tools/list` offers the `read` tools only — a model
that is never shown a write tool does not plan around one, while the refusal stays the rule for a
client that calls one anyway. `Tools` takes the switch as a constructor argument from
`AssistantController`, so the dispatcher reads configuration, never the environment.

| Tool | Mode | Upstream call |
|---|---|---|
| `list_projects` | read | `GET /api/v1/projects` → id, name, organization, record/instrument/field counts |
| `get_project_setup` | read | project detail + `/arms`, `/instruments`, `/instrument-event-mapping` |
| `get_record_status` | read | `GET …/record-status` (rows capped) |
| `export_records` | read | data-API `content=record` via `DataApi::forMember`, `fields[]`/`events[]`, rows capped at 200 with a `truncated` flag |
| `marginal_stats` | read | export one field (≤ 50 000 rows) → §4 stats |
| `ttest` | read | export two fields → §4 Welch |
| `create_project` | write | `POST /api/v1/projects` (§4.5 attributes, whitelisted here as the endpoint whitelists them; the result text names the new id and the arm/event/instrument the project opens with — REQ-AI-015) |
| `create_records` | write | data-API `content=record&action=import&data[…]` (§8.6 semantics; rows ≤ 500) |
| `add_event` | write | `POST …/events` `{arm_num, event_name}` |
| `add_instrument` | write | `POST …/instruments` `{name}` |
| `set_instrument_survey` | write | `PUT …/instruments/{iid}` `{is_survey}` (whitelisted attributes only) |
| `set_instrument_repeatable` | write | `PUT …/instruments/{iid}/repeating` events list |
| `assign_instruments_to_events` | write | `PUT …/instrument-event-mapping` |

**Every per-project tool takes `project_id` or `project_name`** (REQ-AI-008, REQ-AI-009). The model
has a project's name from the question and, without a result to take the id from, guesses one
(seen live: `123`, `1234`, and once an id that existed and was the wrong project); told to call
`list_projects` first, the 8B model did not. So `Tools::projectId()` resolves a name against
`GET /api/v1/projects` — the projects this administrator can see, the same list `list_projects`
shows — and neither argument is `required` in the schema; one of the two is, and its absence is
refused by name. The rules:

* **Exact up to case, whitespace and the separators `_`/`-`.** "heart study" and "heart_study" find
  "Heart Study"; "Heart" does not. A write is confirmed against the name the model wrote
  (REQ-AI-007), and a nearest match would change a project the administrator never saw named.
* **No match** is `not_found`, and the result carries what the next call needs: the projects whose
  name contains the one asked for (or is contained in it), quoted with their ids — or, when none
  does, the first 20 project names. Told only to call `list_projects`, the model passed that advice
  to the administrator instead of following it.
* **Two projects matching** (names are unique as stored, not up to case and separators) is
  `ambiguous`, naming both ids.
* **An id and a name that disagree** are refused with the name's id stated — a guessed id next to
  the right name is caught, not overruled either way.

These failures are the tool's own (`Mcp\ToolFailure`, an `isError` result like any other), not the
API's. Every upstream `ApiException` becomes an `isError` result carrying the API's stable code —
never a stack detail (REQ-CFG-005). A `not_found` for a call that names a `project_id` also says how
to recover: call again with `project_name`, or look the id up with `list_projects`. Reads and writes are audited by the API itself, as on every other page
(REQ-AUD); the assistant adds no separate audit channel.

## 4. Statistics (`web/app/Mcp/Stats.php`, REQ-AI-010)

Pure PHP over exported rows — missing values skipped, numerics parsed leniently:

* **marginal**: value → count + share for categorical fields; for numeric fields additionally n,
  mean, SD, min, max and up to 20 histogram bins (equal width). Bins are what the d3 chart draws.
* **Welch t-test**: two groups from a grouping field (exactly two distinct group values required),
  t, df (Welch–Satterthwaite), two-sided p via the regularized incomplete beta function
  (`betacf` continued fraction, Numerical Recipes form — stdlib math only).

Results are plain JSON numbers/strings; tool text summaries round to four significant digits.

## 5. Browser client (`web/assets/js/`)

* **`mcp-client.js`** — `listTools()` / `callTool(name, args)` over `fetch(POST /mcp)` with
  `Accept: application/json`, `Content-Type: application/json`, `X-CSRF-Token` from the shell's meta
  (REQ-UI-005); a JSON-RPC error or non-2xx throws with the server's code. ~100 lines, DEV-AI-2.
* **`assistant.js`** — on ready: probe WebGPU (`navigator.gpu`), fetch `/assets/models/app-config.json`;
  missing either → render the translated explanation and stop (REQ-AI-012). Otherwise
  `CreateWebEngine` from the vendored `../vendor/webllm/…` ESM bundle with the local app config,
  preload the configured model, then fetch `tools/list` for the tool protocol below.
  * **The tool protocol is the client's, not the engine's.** No request carries the engine's `tools`
    parameter. With `tools`, the vendored bundle constrains every reply to a JSON array of calls
    (`response_format` with its Hermes call schema), so a model holding its answer could only end the
    round by emitting `[]` — and Hermes-3 never did: run live against two projects, it called
    `list_projects`, was handed the right result, and called it again until the repeat rule stopped
    the turn, or wandered through eight rounds of unrelated tools. Instead `toolPrompt()` writes
    Hermes-3's own function-calling prompt (its model card's wording) into a real `system` message
    after Clara's instructions — allowed once `tools` is absent — with one signature per MCP tool
    (`{type: "function", function: {name, description, parameters: inputSchema}}`) inside
    `<tools></tools>`. The model then generates free text, and every round chooses between prose and
    `<tool_call>{"arguments": …, "name": …}</tool_call>` blocks, so a question that needs one call's
    result to make the next is one turn.
  * **Reading a reply** (`readCalls()`): the calls are the run of valid `<tool_call>` blocks after
    any opening prose; a block that is no call at all, when it is the first, is fed back as
    `invalid_request` so the model can correct itself. Hermes-3 does not reliably stop after its
    calls: it opens another block and writes into it the results it imagines (live: "6 projects…
    Project A…" on an installation holding two, two minutes of generation). Everything after the
    run is that invention — not executed, cut from the history (`end`), hidden from the bubble — and
    the stream is stopped there with `interruptGenerate()` as soon as the text after the last call is
    neither whitespace nor the opening of another call (`{"arguments"` or `{"name"`). The same call
    written twice in one reply runs once (arguments compared with sorted keys).
  * **Every generation is bounded**: `max_tokens` = `MAX_REPLY_TOKENS` (2048). Without it a reply that
    never reaches its end-of-turn token runs until the context window is full. An answer that hits
    the cap is kept and the status line says it was cut off (`admin.assistant.status.cut_off`).
  * Loop: user message → streamed tokens appended to the chat, call blocks hidden (REQ-AI-012) →
    tool calls executed → results fed back → the next round, until a round writes no call: its text
    is the answer. A `write` tool pauses for the confirmation dialog showing the
    formatted arguments before `callTool` (REQ-AI-007); cancel feeds a "declined" result back to the model.
  * **A turn ends with the status line saying so.** The loop's last write before generating was
    "Thinking…", and returning from a successful turn set nothing, so an answered page kept claiming
    it was still working — and the round-limit exit left the same stale word under an explanation of
    why it had stopped. An answer now leaves `admin.assistant.status.ready`, and the round limit
    leaves its own sentence; the paths that fail already name their failure (`status.empty_answer`,
    `error.repeat_stopped`, or the report below).
  * **A tool result is wrapped for the model, not just for the protocol.** MLC's compiled template for
    this model (`conv_template.name` `hermes3_llama-3_1`) renders a `tool` turn as its role and its
    content — `roles.tool` plus `role_templates.tool` of `{tool_message}` — and the bundle adds nothing
    of its own (web-llm v0.2.86 contains no `tool_response` string at all). Hermes-3 was trained to
    read a result as `{"name": …, "content": …}` inside `<tool_response></tool_response>` tags, so
    `toolMessage()` writes exactly that; the name ties the result to the call it answers. (Until
    2026-12 the tags were written `< tool_response>`, with a space the model was never trained on.)
    The model's own turn goes into the history as it wrote it, up to the end of its calls, so the
    next round reads its call next to the result. The markers are model-facing formatting, like the
    system prompt; the MCP result on the wire is unchanged.
  * **A repeated call stops the turn.** The same tool with the same arguments twice in one turn means
    the model did not take in the first answer, and a second identical query will not change that — so
    instead of running it up to `MAX_TOOL_ROUNDS` times against its own API, the client marks the line
    `repeated`, says so (`admin.assistant.error.repeat_stopped`) and ends the turn. The refused call is
    still answered in the history: its `tool_calls` entry stays there, and the next question is built on
    these messages, so an unanswered call would follow the user around.
  * The answer is pushed into the history like any other message, which is what lets a follow-up
    question see the reply it follows up.
  * Rendering: assistant/user bubbles as `textContent`; `structuredContent.display` of `"table"` →
    `table-sm`, `"bar_chart"`/`"histogram"` → d3 chart in an inline SVG (REQ-AI-011), drawn 1:1 in
    CSS pixels at its box's width (at most 40rem) and redrawn when that width changes, so its 12px
    labels read the same on a phone and a laptop; a category label too long for its column is cut
    with an ellipsis and carries the full text as an SVG `<title>`. No innerHTML with model or
    server data (REQ-UI-004).
  * Failure reporting: a failed turn reaches three channels, because the generic sentence alone left
    nothing to act on. `console.error` keeps the Error itself (engine subclasses carry their diagnosis
    in the name, e.g. `IntegrityError`); the status line carries one translated clause
    naming it (`admin.assistant.error.turn_detail`); and the chat gets a collapsed details block with
    where the loop stood — stage, round, tool — beside what is loaded: model id, engine, tool count,
    the configured context window and how many characters the last request carried (§7), WebGPU
    adapter, user agent. Those two sizes are what separate a conversation that outgrew its window —
    `ContextWindowSizeExceededError`, thrown mid-turn after the tool work was already done — from a
    model that simply misbehaves. It holds counts and identifiers only, never conversation text: record
    values are data the model reports on, not something to paste into a bug report (REQ-AI-002).
  * **A GPU the browser took back is reported as that, not as its symptom.** An idle or backgrounded
    tab loses its WebGPU device; `MLCEngine` then unloads the model and only logs the loss, so what
    reaches this page is the next request failing over what the unload left behind: with no model
    loaded any more, `ModelNotLoadedError` ("Model not loaded before trying to complete …"). While
    requests still carried `tools` the same event surfaced as `BindingError: Cannot pass deleted
    object as a pointer of type GrammarMatcher` — the bundle's `LLMChatPipeline.dispose()` deletes
    the wasm grammar matcher without clearing its field (vendored web-llm v0.2.86: 11962) — and it
    still would if an unload landed inside a grammar-constrained generation. `DEVICE_LOST_SIGNALS`
    matches both wordings and the engine's own "Device was lost" line (sends are offered only once a
    model loaded, so on this page a missing model means a lost one); the status says
    `admin.assistant.error.device_lost` — reload, then a smaller context or model — and
    `retireEngine()` drops the engine and disables the field: every later request would fail the same
    way, so the page stops offering one (REQ-AI-014). The collapsed report still carries the original
    message, the only trace of the device loss.
* **Policy needed to compile the model**: `Response::CSP` carries `'wasm-unsafe-eval'` in `script-src`.
  Fetching `model_lib` and the shards is `connect-src 'self'`, but *compiling* WebAssembly is judged
  against `script-src`, so a bare `'self'` policy fails inside the engine with "Refused to create a
  WebAssembly object" while every artifact on disk is fine — the model then never loads. The client
  tells the two apart: a refusal names the header (`admin.assistant.error.wasm_blocked`), any other
  engine failure names its message and the fetch script. See `User_Interface_Design.md` §3.2 for why
  this is the policy's only relaxation.

## 6. Section page and mode toggle

* `Navigation::adminSections()` gains `['key' => 'assistant', …]` after `monitoring` (DEV-AI-1);
  `ControlPanelController::renderSection()` dispatches `assistant` to a page rendering
  `views/admin/assistant.php` — chat pane, model status card, write-mode switch, script extras
  `[d3.v7.min.js, assistant.js]`.
* The toggle is a form POST `/admin?action=assistant_mode` (`on|off`) setting the session flag; the
  button state and a persistent read-only notice render from it (REQ-AI-006). `Session::assistantWriteMode()`
  / `setAssistantWriteMode()` hold the flag; it resets with the session.
* **Writes switched off for the installation** (`ASSISTANT_ALLOW_WRITE=0`, REQ-AI-017): the page
  renders the read-only badge and the notice `admin.assistant.mode.disabled` in place of the form,
  so there is no "Enable changes" button; `setAssistantMode()` sets the flag to off whatever it
  was asked, and flashes that notice instead of the "may now make changes" line. A session that
  switched to read-write before the setting changed keeps the flag, but every write tool is
  refused at the dispatcher (§3), and the page shows it read-only.
* The MCP client reads the current mode only as a display default — the server never trusts it (§3).

## 7. Artifacts

* `web/assets/vendor/webllm/` — the pinned `@mlc-ai/web-llm` ESM bundle + licence (admitted row,
  `Technology_Stack_Design.md` §3). Served like every vendor asset.
* `web/assets/models/` — git-ignored; `tools/fetch_assistant_model.sh` downloads a tool-capable
  compiled model (default `Hermes-3-Llama-3.1-8B-q4f32_1-MLC`) plus its `mlc-chat-config.json`,
  `ndarray-cache.json`, the tokenizer files that config lists, the weight shards the manifest lists,
  the `tensor-cache.json` manifest the engine loads those shards through (named by the bundle, not
  by any file in the directory) and the compiled WebGPU library, then writes `app-config.json` whose
  URLs all point into this directory (REQ-AI-003). The script keeps any file already present with
  the size it promises, so a run interrupted halfway is finished by running it again; `--force`
  fetches everything anew. Absent or incomplete artifacts are a supported state (§5).
* **Transfer package (REQ-AI-016).** `--package` (with `--verify`, from an existing install and
  without network) writes `dist/clara-assistant-<MODEL_ID>/` (`PACKAGE_DIR` moves it), replacing an
  earlier package of the same model: parts named `…-partNN-of-MM.tar.gz`, `MODEL_SHA256SUMS`,
  `SHA256SUMS` and a `README.txt` with the server steps. Each part is a complete `.tar.gz` of whole
  files with paths relative to `web/assets/` — not a byte-range split of one archive — so every part
  unpacks alone and in any order. The parts carry exactly the artifacts the script installed and
  verified plus `models/app-config.json` (part 1, with the configs and the compiled library first,
  then the shards in numeric order); strays in the directory never travel. Parts are filled from the
  uncompressed sizes against `PACKAGE_MAX_BYTES` (default 1 000 000 000) minus a reserve for tar
  headers, block padding and gzip's overhead on incompressible data — q4 weights compress by about
  10 %, so a part is never meaningfully smaller than its files — and every finished part is measured
  against the limit again; a single file larger than a part is an error, not a split file.
  `MODEL_SHA256SUMS` lists the pinned digests, not a fresh hash of the disk, in `sha256sum -c`
  format relative to `web/assets/`; `SHA256SUMS` covers the parts and the two text files. The
  default 8B model packs into five parts of at most ~0.9 GB.
* **Which models can be used at all.** The bundle gates `ChatCompletionRequest.tools` on model ids it
  hard-codes (`functionCallingModelIds`: the compiled Hermes-2-Pro and Hermes-3 models), but since the
  client writes its own tool protocol (§5) no request carries `tools`, and that gate no longer applies.
  What a model needs instead is to follow Hermes-3's `<tool_call>`/`<tool_response>` convention from
  the system prompt alone. The fetch script's case list still holds only the Hermes-3 ids (default
  `Hermes-3-Llama-3.1-8B-q4f32_1-MLC` at ~5.8 GB, or `Hermes-3-Llama-3.2-3B-q4f16_1-MLC` at ~2.3 GB
  for a small GPU) — the models this protocol was written for and checked against; admitting another
  is a matter of adding its case and checking it live, not of a dependency's list.
* **The context-window override, and what it costs.** The model's own `mlc-chat-config.json` declares
  131072 tokens and the KV cache is allocated up front for whatever the loaded config says, so
  `app-config.json` has to override it — without one the engine asks the GPU for its whole window
  before generating a token. The fetch script computes the number rather than hardcoding it:
  `CONTEXT_WINDOW_SIZE=<tokens>` when given (clamped to what the model declares), otherwise the window
  the model was **trained** at — `model_config.rope_scaling.original_max_position_embeddings`, 8192 for
  every Llama-3.1-based id here, falling back to the bundle's conservative 4096 where a config has no
  rope scaling. Trained-at is the ceiling worth having: past it the model runs on extrapolated
  positions, an unasked-for quality gamble, while below it a tool round can stop fitting — thirteen tool
  schemas are ~5.3 kB of JSON folded into every prompt, plus whatever the last call returned, and a
  round that no longer fits is `ContextWindowSizeExceededError`, not a truncation.
  The price is arithmetic: `2 × layers × kv_heads × head_dim` bytes per token (K and V, float16) for
  the whole window — 128 KiB/token for Hermes-3-Llama-3.1-8B, so 512 MB at 4096, 1 GB at this default,
  and 16 GB at its declared maximum, which is a load that dies on any ordinary card.
* **`vram_required_MB` is a stated figure, not a gate.** The script sizes it as weights + cache +
  ~950 MB of logits and buffers, which reproduces what the bundle records for
  Hermes-3-Llama-3.1-8B-q4f32_1 at its own 4096 window (5771 against 5779) — but web-llm v0.2.86 never
  reads the field, so nothing refuses an over-large install: it dies mid-load as `DeviceLostError`,
  whose message advises "a smaller context length". The number is there so an administrator can tell
  that failure apart from a broken artifact, and so the install says what it needs before it runs.
* `tools/assistant_model_hashes.txt` — one `<sha256>  <MODEL_ID>/<file>` line per artifact, the integrity
  control behind `web/assets/models/`. Size checks prove only that a file is the length its own manifest claims;
  the compiled `.wasm` pulled into `web/assets/models/` runs as browser code under this application's origin
  with the assistant's API access, so without a pinned digest the install trusts whatever `huggingface.co`
  and `raw.githubusercontent.com` answer on the day the script runs. `--pin` writes the manifest once, from
  a network somebody trusts; reviewing it (against upstream release notes, or a second fetch over another
  path) and committing it is the human step — nothing here can distinguish a genuine artifact from one
  substituted before anyone looked. Every later run verifies against it and installs nothing unmatched, an
  absent manifest being a refusal rather than a fallback to size checks, and `--verify` re-checks an existing
  install with no network at all (§3 review rule, REQ-TECH-021's standard for vendor assets). The same digests
  go into `app-config.json` under the bundle's own `integrity` key (`.config`, `.model_lib`, `.tokenizer`), so
  the check repeats in the browser on every load and a directory modified after install fails with an
  `IntegrityError` instead of executing. Keys are per `MODEL_ID`, and pinning one model keeps another model's
  entries in the same file. The repository does not carry the manifest yet: until a `--pin` run has been
  reviewed and committed, the script refuses every install, and the assistant section shows its
  no-model state (REQ-AI-012).

## 8. Tests

Playwright (`e2e/tests/assistant.spec.ts`, REQ-TECH-028): the section renders for an admin with a
"model not installed / WebGPU unavailable" state; the MCP endpoint is exercised from the page's own
session — `tools/list` shape, a read tool round-trip, and the server-side refusal of a write tool in
read-only mode (REQ-AI-006). The conversation loop runs against a stubbed engine that answers in
the §5 protocol: no request carries `tools` and every one carries `max_tokens`; the system message
holds the tool signatures; a call streamed in pieces never shows in the bubble; the model's call and
its `<tool_response>` reach the next round; a second call can follow the first result in one turn; a
repeated call is stopped; a reply hitting the cap says so. Name resolution runs against the live
endpoint: by name, in another case and with `_`/`-` separators, the same project as by id; a partial
name not found but offered as a candidate; an unknown name answered with the project list; an id and
name that disagree refused; neither argument refused; a write tool resolving the same way. Stats helpers are verified against hand-computed values,
including the p-value against a known reference (e.g. t = 2.1, df = 18 → p ≈ 0.0489).

## 9. Rationale and Trade-offs

Why the assistant takes the shape of §1, and what each choice costs. The decision records DEV-AI-1…3 (`Requirements/AI_Assistant_Requirements.md` §8) carry the requirement-level reasoning.

- **The model runs in the administrator's browser.** WebLLM on WebGPU, loaded from weights hosted by the installation itself (§7, ASM-AI-2), keeps the application usable without internet access and sends no prompt or tool result to a third party. The cost is a capable GPU and a multi-gigabyte download per browser, and a device that cannot hold the model fails at load time rather than being refused up front (§7).
- **PHP holds the tools and every permission decision** (§1, §3). The browser is untrusted: the write-mode flag it shows is a display default the server never trusts (§6), and every tool runs through the same API calls, with the same permission checks, as the rest of the web layer. A second permission model for the assistant would be a second place to get authorization wrong.
- **Hand-written MCP halves instead of an SDK** (DEV-AI-2). An npm SDK needs a build step (REQ-TECH-001) and no PHP MCP library is on the allowlist (REQ-TECH-026). Implementing only the subset REQ-AI-004/005 names keeps the code small; conformance is checked against the protocol shapes in the tests of §8 rather than inherited.
- **Tool failures are results, not protocol errors** (§2, REQ-AI-012). An `isError` result carrying the API's stable code is something the model can read and re-plan around; a JSON-RPC error would end the turn with nothing for the model to act on.
- **A repeated call ends the turn** (§5). The same tool with the same arguments twice means the model did not take in the first answer; running it again up to `MAX_TOOL_ROUNDS` times would spend API calls without changing the outcome.
- **The tool protocol lives in the client, in free text** (§5). The engine's `tools` path forces every reply into a JSON array of calls, and Hermes-3 never chose the empty array that ends a turn, so the assistant could not answer at all. Writing Hermes-3's own prompt and parsing its `<tool_call>` blocks lets every round answer or call again. The cost is that nothing constrains the output any more: a malformed call is possible (fed back as `invalid_request`), and the model's habit of inventing results after its calls has to be cut off by the client (`readCalls()`, `interruptGenerate()`).
- **Pinned digests over size checks** (§7). The compiled `.wasm` runs as browser code under the application's origin, so the install trusts nothing it cannot match against a reviewed manifest, and the browser repeats the check on every load.

## 10. Edge Cases and Failure Modes

| Situation | Behavior | Specified in |
|---|---|---|
| An upstream API call fails inside a tool | The tool returns `isError: true` with the API's stable code; the model sees it and may re-plan | §2, §3, REQ-AI-012 |
| The model repeats an identical tool call in one turn | The client marks the line `repeated`, shows `admin.assistant.error.repeat_stopped` and ends the turn; the refused call stays answered in the history | §5 |
| A write tool is called in read-only mode | Refused by the server's mode gate, whatever the client believes the mode to be | §3, §6, §8 |
| The CSP lacks `'wasm-unsafe-eval'` | The engine fails with "Refused to create a WebAssembly object"; the client names the header (`admin.assistant.error.wasm_blocked`) instead of blaming the artifacts | §5 |
| The configured model does not follow the Hermes-3 tool convention | No engine gate applies any more (§7); such a model answers in prose without calling tools, or writes blocks that are fed back as `invalid_request` — the fetch script offers only the Hermes-3 ids checked against this protocol | §7 |
| The model or its context window does not fit the GPU | web-llm does not refuse the install; the load dies as `DeviceLostError`. `vram_required_MB` states the need so an administrator can tell this from a broken artifact | §7 |
| The browser releases the GPU after the model loaded (idle or backgrounded tab) | The engine unloads itself and the next request fails with `ModelNotLoadedError` (formerly over a freed grammar matcher, `BindingError`); the client recognises either as device loss, reports it as such and retires the engine, so no further turn is offered against it | §5, REQ-AI-014 |
| The model writes its calls and goes on to invent their results | Only the leading run of valid `<tool_call>` blocks is executed and kept; generation is interrupted where the invention starts | §5 |
| A reply never reaches its end-of-turn token | Generation stops at `MAX_REPLY_TOKENS`; an answer cut there is shown and the status says it was cut off | §5 |
| The model guesses a project id | Per-project tools take `project_name`, which the model then uses; a guessed id that misses comes back with the instruction to call again by name, and a guessed id next to a name that names another project is refused | §3 |
| The model names a project by part of its name | `not_found` with the candidates whose names contain it, quoted with their ids; nothing is picked for it | §3 |
| A model asks for several projects at once | Each `create_project` call is executed and confirmed on its own — ten projects asked for in one message are ten dialogs, run in one round when the model batches the calls (REQ-AI-015) | §3, §5 |
| A conversation outgrows the context window | `ContextWindowSizeExceededError` mid-turn, not a truncation; the failure details show the configured window and the size of the last request | §5, §7 |
| Model files are absent or incomplete | A supported state: the section reports it, and re-running the fetch script completes an interrupted download | §5, §7 |
| A model file is changed after install | The browser's integrity check fails with `IntegrityError`, and nothing executes | §7 |
| A turn fails for any other reason | Three channels: `console.error` with the error object, a translated status clause, and a collapsed details block with counts and identifiers only — never conversation text | §5 |
