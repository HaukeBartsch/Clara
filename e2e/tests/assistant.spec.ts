import type { Page } from "@playwright/test"
import { expect, test } from "./fixtures"
import { readFileSync } from "node:fs"
import path from "node:path"
import url from "node:url"

// The Clara assistant section and its MCP endpoint (AI_Assistant area, Plan D4): the page renders
// for an administrator, the protocol answers on this application's own route, and — the rule that
// matters most — a write tool is refused **server-side** while the session is read-only
// (REQ-AI-006), independent of anything the browser shows. The model itself is not exercised:
// CI browsers have no WebGPU, and the engine's states are asserted as far as they reach here.

const here = path.dirname(url.fileURLToPath(import.meta.url))

const ADMIN_EMAIL = "admin@example.org"
const ADMIN_PASSWORD = "clara-dev-481516-pw" // dev-stack.sh: "${stack_seed}-pw", development only

async function signInAsAdmin(page: Page): Promise<void> {
  await page.goto("/login")
  await page.getByRole("radio", { name: "Local", exact: true }).check()
  await page.fill("#login-email", ADMIN_EMAIL)
  await page.fill("#login-password", ADMIN_PASSWORD)
  await page.locator('form[action="/login?action=credentials"] button[type="submit"]').click()
  await expect(page.locator('header a[href="/admin"]')).toBeVisible()
}

/** One JSON-RPC call from the signed-in page context (session cookie + CSRF meta, like mcp-client.js). */
async function mcp(page: Page, method: string, params: Record<string, unknown>): Promise<Record<string, never>> {
  return page.evaluate(async ({ method, params }) => {
    const token = document.querySelector("meta[name=csrf-token]")?.getAttribute("content") || ""
    const response = await fetch("/mcp", {
      method: "POST",
      headers: { Accept: "application/json", "Content-Type": "application/json", "X-CSRF-Token": token },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method, params }),
    })

    return (await response.json()) as Record<string, never>
  }, { method, params })
}

/** The project names this session's own `list_projects` tool sees — what the model would be told. */
async function projectNames(page: Page): Promise<Array<string>> {
  const listed = await mcp(page, "tools/call", { name: "list_projects", arguments: {} })
  const rows = (listed.result as unknown as { structuredContent?: { rows?: Array<{ name: string }> } }).structuredContent?.rows ?? []

  return rows.map((row) => row.name)
}

/**
 * Replaces the vendored engine with one that answers the way Hermes-3 does under this client's own
 * tool protocol — free text, a call written as a `<tool_call>` block — and records every request it
 * receives in `window.__engineCalls`. The question picks the scenario: an ordinary call followed by a
 * prose answer; "repeat yourself", a model that ignores its result and asks for the same call again;
 * "chain", a second call built on the first one's result; "ramble", a reply cut off by `max_tokens`.
 */
async function stubHermesEngine(page: Page): Promise<void> {
  await page.addInitScript(() => {
    ;(window as unknown as Record<string, unknown>).__engineCalls = []
  })
  await page.route("**/vendor/webllm/web-llm.mjs", (route) =>
    route.fulfill({
      contentType: "text/javascript",
      body: `
          const calls = []
          window.__engineCalls = calls
          const delta = (part, reason) => ({ choices: [{ delta: part, finish_reason: reason || null, index: 0 }] })
          // Streamed in pieces that split the tag itself: the bubble must never show a half-written
          // "<tool" while the rest of the block is still arriving.
          const askFor = (name, args) => [
            delta({ content: "<tool" }),
            delta({ content: "_call>\\n{\\"arguments\\": " + JSON.stringify(args) + ", " }),
            delta({ content: "\\"name\\": " + JSON.stringify(name) + "}\\n</tool_call>" }),
            delta({}, "stop"),
          ]
          const say = (text, reason) => [delta({ content: text }), delta({}, reason || "stop")]
          export async function CreateMLCEngine(modelId, options) {
            if (options && options.initProgressCallback) { options.initProgressCallback({ progress: 1 }) }
            return {
              chat: {
                completions: {
                  create(request) {
                    calls.push(JSON.parse(JSON.stringify({ messages: request.messages, tools: request.tools, max_tokens: request.max_tokens })))
                    const messages = request.messages
                    const question = [...messages].reverse().find((message) => message.role === "user").content
                    const results = messages.slice(messages.findLastIndex((message) => message.role === "user")).filter((message) => message.role === "tool").length
                    let chunks
                    if (question.includes("repeat yourself")) {
                      chunks = askFor("list_projects", {})
                    } else if (question.includes("chain") && results === 1) {
                      chunks = askFor("get_project_setup", { project_id: 1 })
                    } else if (question.includes("ramble")) {
                      chunks = say("Projects, projects, and more", "length")
                    } else if (results === 0) {
                      chunks = askFor("list_projects", {})
                    } else {
                      chunks = say("One project, 42 records.")
                    }
                    return (async function* () { for (const chunk of chunks) { yield chunk } })()
                  },
                },
              },
            }
          }
        `,
    }),
  )
  // WebGPU is missing in CI browsers, so the probe is answered too: what is under test is the
  // conversation loop, and the probe would otherwise stop before the engine is ever created.
  await page.addInitScript(() => {
    Object.defineProperty(window.navigator, "gpu", { value: {}, configurable: true })
  })
  // The same reasoning covers the install check one step earlier: with no `app-config.json` on disk
  // — every checkout that has not run tools/fetch_assistant_model.sh, CI included — startup reports
  // "model missing" and stops before this stub is called, so the loop under test never runs. Naming
  // a model here is part of stubbing the engine, not a claim about what is installed.
  await page.route("**/assets/models/app-config.json", (route) =>
    route.fulfill({
      contentType: "application/json",
      body: JSON.stringify({ model_id: "Hermes-3-Llama-3.2-3B-q4f16_1-MLC", model_list: [] }),
    }),
  )
}

/** The requests the stubbed engine received, newest last. */
type EngineCall = { messages: Array<{ role: string; content: string | null }>; tools: unknown; max_tokens: unknown }

async function engineCalls(page: Page): Promise<Array<EngineCall>> {
  return (await page.evaluate(() => (window as unknown as Record<string, unknown>).__engineCalls)) as Array<EngineCall>
}

test.describe("clara assistant (AI_Assistant)", () => {
  test.skip(!process.env.CLARA_WEB_URL, "CLARA_WEB_URL not set — no running web/ application to drive")

  test("the section renders inside the Control Panel", async ({ page }) => {
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    await expect(page.locator("#clara-nav a[href='/admin?section=assistant']")).toBeVisible()
    await expect(page.getByRole("heading", { name: "Assistant" })).toBeVisible()
    // Read-only is the default state the page shows (REQ-AI-006).
    await expect(page.getByText("Read-only", { exact: true })).toBeVisible()
    await expect(page.locator("[data-clara-as-form]")).toBeVisible()
    await expect(page.getByRole("button", { name: "Send", exact: true })).toHaveCount(0)
    await expect(page.getByRole("button", { name: "New chat", exact: true })).toBeVisible()
    // The field states its own key contract, so it has to be on the page with it (assistant.js).
    await expect(page.locator("#clara-as-input-hint")).toBeVisible()
  })

  test("every string the client asks for is on the page", async ({ page }) => {
    // `t()` answers an unknown key with the key itself, so a message whose name was left out of
    // ControlPanelController's jsKeys list renders as `admin.assistant.error.…`. The sentence that
    // explains a CSP-blocked WebAssembly compile spent its first release doing exactly that: the
    // text was in en.php, the list had never heard of it. Both halves are checked from here — the
    // file the client reads, and the block this page injects (View.php's `script[data-i18n]`).
    const client = readFileSync(path.join(here, "..", "..", "web", "assets", "js", "assistant.js"), "utf8")
    const asked = [...new Set(client.match(/admin\.assistant\.[a-z0-9_.]*/g) ?? [])]
    expect(asked.length).toBeGreaterThan(10) // the scrape found this client's strings at all

    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")
    const injected = Object.keys(
      await page.locator("script[data-i18n]").evaluate((node) => JSON.parse(node.textContent || "{}") as Record<string, string>),
    )

    // A key ending in `.` is completed at runtime (`"admin.assistant.who." + role`), so it counts as
    // answered when any injected key hangs off it.
    const missing = asked
      .map((key) => key.replace(/\.$/, ""))
      .filter((key) => !injected.includes(key) && !injected.some((name) => name.startsWith(key + ".")))
    expect(missing).toEqual([])
  })

  test("Enter sends the message; Shift+Enter writes a line break instead", async ({ page }) => {
    // The engine needs WebGPU, which these browsers do not have, so the field is enabled by hand:
    // what is under test is this page's keyboard contract — which key starts a turn — and not the
    // model. The turn itself fails at the engine, so only the bubble and the field are inspected.
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    const input = page.locator("[data-clara-as-input]")
    await expect(input).toBeVisible()
    await input.evaluate((node) => {
      (node as HTMLTextAreaElement).disabled = false
    })

    await input.click()
    await input.pressSequentially("first line")
    await input.press("Shift+Enter")
    await input.pressSequentially("second line")

    // Shift+Enter is a newline in the field and nothing else — no message leaves it.
    await expect(input).toHaveValue("first line\nsecond line")
    await expect(page.locator(".clara-as-msg-user")).toHaveCount(0)

    // Enter sends: the whole text becomes one user bubble, and the field clears for the next turn.
    // textContent, not innerText — the rendered paragraph collapses the line break to a space,
    // while what matters here is that the newline travelled into the message intact.
    await input.press("Enter")
    await expect(page.locator(".clara-as-msg-user")).toHaveCount(1)
    expect(await page.locator(".clara-as-msg-user p").textContent()).toBe("first line\nsecond line")
    await expect(input).toHaveValue("")
  })

  test("a turn that fails says what failed, not only that something did", async ({ page }) => {
    // No engine in these browsers, so every send dies at the first stream — the state the report
    // exists for, reached without a GPU. What is asserted is this page's own context (the step, the
    // round, whether an engine was there at all), since the engine's message differs per browser;
    // REQ-AI-012 asks for an actionable state, and the bare "could not answer" sentence gave an
    // administrator nothing to act on and nothing to paste anywhere.
    await signInAsAdmin(page)
    // The config answers 404 so startup stops at "no model installed": a browser here that does
    // have WebGPU would otherwise start fetching gigabytes of weights in the background, fail at
    // some point during this test, and report *that* failure into the same chat log.
    await page.route("**/assets/models/app-config.json", (route) => route.fulfill({ status: 404 }))
    await page.goto("/admin?section=assistant")

    const input = page.locator("[data-clara-as-input]")
    await input.evaluate((node) => {
      (node as HTMLTextAreaElement).disabled = false
    })
    await input.fill("hello")
    await input.press("Enter")

    const status = page.locator("[data-clara-as-status]")
    await expect(status).toContainText("The model could not answer:")
    // The translated sentence resolved from the injected block, so the key is on the page's list.
    await expect(status).not.toContainText("admin.assistant.error")

    const details = page.locator("[data-clara-as-diagnostics]")
    await expect(details).toHaveCount(1)
    await details.locator("summary").click()
    await expect(details).toContainText("Technical details")
    await expect(details).toContainText("stage=stream")
    await expect(details).toContainText("round=1/")
    await expect(details).toContainText("engine=absent")
    // Counts, never content: the report must not become a place record values collect.
    await expect(details).toContainText("messages=2")
  })

  test("a GPU the browser took back is named as that, and the dead model stops being offered", async ({ page }) => {
    // A real sequence on Safari/macOS: the tab idles, the WebGPU device is released, and WebLLM
    // unloads the model. The engine only logs the loss; what reaches this page is the next request
    // failing because no model is loaded any more (`ModelNotLoadedError`). Two rules are under test:
    // an administrator is told what went away and what to do (reload), in words, not in engine
    // internals — and the page stops accepting messages for a model that cannot generate again.
    await signInAsAdmin(page)
    // As in stubHermesEngine: with no config on disk startup stops at "model missing", and this
    // scenario needs a model that reported ready once before its device went away.
    await page.route("**/assets/models/app-config.json", (route) =>
      route.fulfill({
        contentType: "application/json",
        body: JSON.stringify({ model_id: "Hermes-3-Llama-3.2-3B-q4f16_1-MLC", model_list: [] }),
      }),
    )
    await page.route("**/vendor/webllm/web-llm.mjs", (route) =>
      route.fulfill({
        contentType: "text/javascript",
        body: `
          export async function CreateMLCEngine() {
            return {
              chat: { completions: { create() {
                const failure = new Error("Model not loaded before trying to complete ChatCompletionRequest. Please ensure you have called MLCEngine.reload(model) to load the model before initiating APIs, or initialize your engine using CreateMLCEngine() with a valid model configuration.")
                failure.name = "ModelNotLoadedError"
                throw failure
              } } },
            }
          }
        `,
      }),
    )
    await page.addInitScript(() => {
      Object.defineProperty(window.navigator, "gpu", { value: {}, configurable: true })
    })
    await page.goto("/admin?section=assistant")

    const status = page.locator("[data-clara-as-status]")
    // The model reports ready first: the device only goes once a turn is asked of it, which is
    // exactly why the failure cannot be caught at load time.
    await expect(status).toContainText("Model ready:")

    const input = page.locator("[data-clara-as-input]")
    await input.fill("list the projects")
    await input.press("Enter")

    await expect(status).toContainText("This page lost its GPU")
    // The engine's wording belongs in the report below, not in the line that is read aloud.
    await expect(status).not.toContainText("ModelNotLoadedError")
    await expect(status).not.toContainText("admin.assistant.error")
    await expect(input).toBeDisabled()

    const details = page.locator("[data-clara-as-diagnostics]")
    await expect(details).toHaveCount(1)
    await details.locator("summary").click()
    // Retired rather than merely errored: the next turn would have met the same dead handle.
    await expect(details).toContainText("engine=absent")
    await expect(details).toContainText("ModelNotLoadedError")
  })

  test("the tool loop speaks Hermes' own format, in free text", async ({ page }) => {
    // The engine is replaced, not skipped: what this client owes the model is observable only in the
    // requests it sends, and CI browsers have no GPU. The vendored engine's `tools` parameter is never
    // used — it forces every reply into a JSON array of calls, and Hermes-3 then never stops calling
    // (AI_Assistant_Design.md §5) — so the protocol travels in the system prompt and the replies.
    await stubHermesEngine(page)
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    const input = page.locator("[data-clara-as-input]")
    await expect(input).toBeEnabled({ timeout: 15000 })
    await input.fill("how many projects are there?")
    await input.press("Enter")

    // The tool call the model wrote ran for real, through this application's own endpoint.
    await expect(page.locator(".clara-as-tool").first()).toContainText("list_projects")
    await expect(page.locator(".clara-as-tool").first()).toContainText("done")
    // The bubble holds the prose and nothing of the call block that preceded it.
    await expect(page.locator(".clara-as-msg-assistant p").last()).toHaveText("One project, 42 records.")
    // The turn is over and the status line says so. It last read "Thinking…" on the way into the
    // stream, and an answered page used to go on claiming it was still working.
    await expect(page.locator("[data-clara-as-status]")).toContainText("Ready for the next question.")

    const calls = await engineCalls(page)
    // One round that called, one that answered.
    expect(calls.length).toBe(2)
    for (const call of calls) {
      // 1. No request hands the engine `tools`, and every one is bounded in length.
      expect(call.tools).toBeUndefined()
      expect(Number(call.max_tokens)).toBeGreaterThan(0)
      // 2. The system message carries Clara's instructions and the tool protocol with the signatures.
      expect(call.messages[0].role).toBe("system")
      expect(call.messages[0].content ?? "").toContain("You are Clara")
      expect(call.messages[0].content ?? "").toContain("<tools>")
      expect(call.messages[0].content ?? "").toContain("\"name\":\"list_projects\"")
      expect(call.messages[0].content ?? "").toContain("<tool_call>")
    }
    // 3. The model's own call stays in the history verbatim, and its result follows it, wrapped the
    //    way Hermes-3 was trained to read one and named after the tool that produced it.
    const second = calls[1].messages
    const asked = second.find((message) => message.role === "assistant")
    expect(asked?.content ?? "").toContain("<tool_call>")
    const answered = second.find((message) => message.role === "tool")
    expect(answered?.content ?? "").toMatch(/^<tool_response>\n\{"name":"list_projects","content":/)
    expect(answered?.content ?? "").toMatch(/<\/tool_response>$/)

    // And the answer stays in the conversation: a follow-up sees the reply it follows up.
    await input.fill("and its records?")
    await input.press("Enter")
    await expect(page.locator(".clara-as-msg-assistant p").last()).toHaveText("One project, 42 records.")
    const followUp = await engineCalls(page)
    expect(JSON.stringify(followUp[followUp.length - 1].messages)).toContain("One project, 42 records.")
  })

  test("a result can lead to a further call before the answer", async ({ page }) => {
    // The reason the protocol moved out of the engine: every round may call again or answer, so a
    // question that needs the project list first and a project's setup second is one turn.
    await stubHermesEngine(page)
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    const input = page.locator("[data-clara-as-input]")
    await expect(input).toBeEnabled({ timeout: 15000 })
    await input.fill("chain: which instruments does the first project have?")
    await input.press("Enter")

    await expect(page.locator(".clara-as-msg-assistant p").last()).toHaveText("One project, 42 records.")
    const toolLines = page.locator(".clara-as-tool")
    await expect(toolLines).toHaveCount(2)
    await expect(toolLines.nth(0)).toContainText("list_projects")
    // Whatever the API says about project 1 on this stack, the call was made and answered.
    await expect(toolLines.nth(1)).toContainText("get_project_setup")
    const calls = await engineCalls(page)
    expect(calls.length).toBe(3)
    expect(calls[2].messages.filter((message) => message.role === "tool")).toHaveLength(2)
  })

  test("a reply that runs into the token cap says it was cut off", async ({ page }) => {
    await stubHermesEngine(page)
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    const input = page.locator("[data-clara-as-input]")
    await expect(input).toBeEnabled({ timeout: 15000 })
    await input.fill("ramble about the projects")
    await input.press("Enter")

    await expect(page.locator(".clara-as-msg-assistant p").last()).toHaveText("Projects, projects, and more")
    await expect(page.locator("[data-clara-as-status]")).toContainText("cut off")
    await expect(page.locator("[data-clara-as-status]")).not.toContainText("admin.assistant")
  })

  test("a model that ignores the result it was handed is stopped, not indulged", async ({ page }) => {
    // Repeating an identical call cannot improve the answer, and up to MAX_TOOL_ROUNDS of the same
    // query is the worst thing this page can do to its own API while looking like it is thinking.
    await stubHermesEngine(page)
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    const input = page.locator("[data-clara-as-input]")
    await expect(input).toBeEnabled({ timeout: 15000 })
    await input.fill("repeat yourself please")
    await input.press("Enter")

    await expect(page.locator("[data-clara-as-status]")).toContainText("asked to run list_projects a second time")
    // One execution, then the duplicate named and refused: two lines, only one of them "done".
    const toolLines = page.locator(".clara-as-tool")
    await expect(toolLines).toHaveCount(2)
    await expect(toolLines.nth(0)).toContainText("done")
    await expect(toolLines.nth(1)).toContainText("repeated")
    expect((await engineCalls(page)).length).toBe(2)
  })

  test("the MCP endpoint speaks the protocol on this origin only", async ({ page }) => {
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    const init = await mcp(page, "initialize", { protocolVersion: "2025-03-26", capabilities: {}, clientInfo: { name: "spec", version: "0" } })
    expect(init.result).toBeTruthy()
    expect((init.result as Record<string, string>).serverInfo.name).toBe("clara-assistant")

    const tools = await mcp(page, "tools/list", {})
    const names = ((tools.result as Record<string, Array<Record<string, string>>>).tools).map((tool) => tool.name)
    for (const expected of ["list_projects", "marginal_stats", "ttest", "create_records", "add_event", "create_project"]) {
      expect(names).toContain(expected)
    }
    // The mode gate is not visible in the protocol shape — it lives on the server.
    for (const tool of (tools.result as Record<string, Array<Record<string, unknown>>>).tools) {
      expect(tool.x_mode).toBeUndefined()
    }

    // A guessed project id is answered with where real ids come from, so the model can recover.
    const guessed = await mcp(page, "tools/call", { name: "get_project_setup", arguments: { project_id: 2147483647 } })
    const guessedResult = guessed.result as { isError?: boolean; content: Array<{ text: string }> }
    expect(guessedResult.isError).toBe(true)
    expect(guessedResult.content[0].text).toMatch(/^not_found: /)
    expect(guessedResult.content[0].text).toContain("with the project's name as project_name instead")
  })

  test("write tools are refused while the session is read-only, and allowed after enabling", async ({ page }) => {
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    // A project id no stack reaches: only the mode gate is under test here, and once it lets the
    // call through, a real id would put "spec-row" into whichever spec's project happened to be
    // created first on the stack (export.spec.ts counts its records exactly).
    const call = () => mcp(page, "tools/call", { name: "create_records", arguments: { project_id: 2147483647, records: [{ record_id: "spec-row" }] } })

    // Read-only (the default): the dispatcher refuses before anything reaches the API (REQ-AI-006).
    const refused = await call()
    const refusedResult = refused.result as { isError: boolean; content: Array<{ text: string }> }
    expect(refusedResult.isError).toBe(true)
    expect(refusedResult.content[0].text).toContain("read_only")

    // Switch the session to read-write through the section's own form (REQ-AI-006), then back.
    await page.locator('form[action="/admin?action=assistant_mode"] button[type="submit"]').click()
    await expect(page.getByText("Read & write", { exact: true })).toBeVisible()

    const after = await call()
    const afterResult = after.result as { isError?: boolean; content: Array<{ text: string }> }
    // Whatever the API now says (permissions, unknown project), it is no longer the mode refusal.
    expect(afterResult.content[0].text ?? "").not.toContain("read_only")

    await page.locator('form[action="/admin?action=assistant_mode"] button[type="submit"]').click()
    await expect(page.getByText("Read-only", { exact: true })).toBeVisible()
  })

  test("create_project makes one project per call, under the endpoint's own rules", async ({ page }) => {
    // REQ-AI-015: this tool is a mapping onto POST /api/v1/projects and nothing more. Read-only
    // refuses it before anything is sent; a taken name answers with the API's conflict; an attribute
    // §4.5 does not list is refused by name rather than dropped on the way through — the project
    // that gets created has to answer to the payload the administrator confirmed (REQ-AI-007).
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")

    const name = `Spec ${Date.now()}`
    const call = (args: Record<string, unknown>) => mcp(page, "tools/call", { name: "create_project", arguments: args })

    const refused = await call({ project_name: name })
    expect((refused.result as { content: Array<{ text: string }> }).content[0].text).toContain("read_only")

    await page.locator('form[action="/admin?action=assistant_mode"] button[type="submit"]').click()
    await expect(page.getByText("Read & write", { exact: true })).toBeVisible()

    const created = await call({ project_name: name, organization: "Specification Ward" })
    const result = created.result as { isError?: boolean; content: Array<{ text: string }>; structuredContent?: Record<string, unknown> }
    expect(result.isError).toBeUndefined()
    const projectId = Number(result.structuredContent?.project_id)
    expect(projectId).toBeGreaterThan(0)
    // What the model reads has to carry what it cannot guess: the id every later write needs, and the
    // arm, event and instrument the endpoint created together with the project (REQ-API-050).
    expect(result.content[0].text).toContain(String(projectId))
    expect(result.content[0].text).toContain("baseline_arm_1")

    expect(await projectNames(page)).toContain(name)

    const dupe = await call({ project_name: name })
    const dupeResult = dupe.result as { isError?: boolean; content: Array<{ text: string }> }
    expect(dupeResult.isError).toBe(true)
    expect(dupeResult.content[0].text).toContain("already exists")

    const invented = await call({ project_name: `${name} second`, colour: "blue" })
    const inventedResult = invented.result as { isError?: boolean; content: Array<{ text: string }> }
    expect(inventedResult.isError).toBe(true)
    expect(inventedResult.content[0].text).toContain("colour")
  })

  test("a per-project tool finds its project by name as well as by id", async ({ page }) => {
    // The model has the project's name from the question and guesses ids it does not have, so every
    // per-project tool takes project_name too — matched exactly up to case, never by nearest name,
    // because a write is confirmed against the name the model wrote (REQ-AI-007).
    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")
    await page.locator('form[action="/admin?action=assistant_mode"] button[type="submit"]').click()
    await expect(page.getByText("Read & write", { exact: true })).toBeVisible()

    const name = `Named Lookup ${Date.now()}`
    const created = await mcp(page, "tools/call", { name: "create_project", arguments: { project_name: name } })
    const projectId = Number((created.result as { structuredContent?: Record<string, unknown> }).structuredContent?.project_id)
    expect(projectId).toBeGreaterThan(0)

    type Result = { isError?: boolean; content: Array<{ text: string }> }
    const setup = async (args: Record<string, unknown>) =>
      (await mcp(page, "tools/call", { name: "get_project_setup", arguments: args })).result as unknown as Result

    // By name, and by the same name in another case with extra spaces: the same project as by id.
    const byId = await setup({ project_id: projectId })
    const byName = await setup({ project_name: name })
    const loosely = await setup({ project_name: `  ${name.toUpperCase()} ` })
    expect(byId.isError).toBeUndefined()
    expect(byName.content[0].text).toBe(byId.content[0].text)
    expect(loosely.content[0].text).toBe(byId.content[0].text)

    // An id and a name that agree are fine; ones that do not are refused with the right id named.
    expect((await setup({ project_id: projectId, project_name: name })).isError).toBeUndefined()
    const clash = await setup({ project_id: 2147483647, project_name: name })
    expect(clash.isError).toBe(true)
    expect(clash.content[0].text).toContain(`(id ${projectId}) name different projects`)

    // No nearest match: part of the name is not found, but the result offers the candidates.
    const partial = await setup({ project_name: name.slice(0, -3) })
    expect(partial.isError).toBe(true)
    expect(partial.content[0].text).toMatch(/^not_found: No project is named/)
    expect(partial.content[0].text).toContain(`"${name}" (id ${projectId})`)
    // A name nothing resembles is answered with the project names, to pick from in the next call.
    const unknown = await setup({ project_name: `Zzz ${Date.now()}` })
    expect(unknown.content[0].text).toContain("The projects are: ")
    // Separators a model rewrites a name with do not count: "named_lookup-…" is the same name.
    const snake = await setup({ project_name: name.toLowerCase().replace(" ", "_").replace(" ", "-") })
    expect(snake.content[0].text).toBe(byId.content[0].text)

    // Neither argument: the tool says which two it takes.
    const neither = await setup({})
    expect(neither.isError).toBe(true)
    expect(neither.content[0].text).toContain("project_name (its name) or project_id (its id)")

    // A write tool resolves the name the same way (write mode is on for this session).
    const added = (await mcp(page, "tools/call", { name: "add_instrument", arguments: { project_name: name, name: "by_name_form" } })).result as unknown as Result
    expect(added.isError).toBeUndefined()
    expect((await setup({ project_id: projectId })).content[0].text).toContain("by_name_form")

    await page.locator('form[action="/admin?action=assistant_mode"] button[type="submit"]').click()
    await expect(page.getByText("Read-only", { exact: true })).toBeVisible()
  })

  test("a project the model asks for waits for the click that confirms it", async ({ page }) => {
    // REQ-AI-007 on the tool that opens a project: the arguments are on screen first, and until the
    // confirmation there is no project to find. The engine is stubbed to ask for exactly one — ten
    // projects are this round ten times over, which is what REQ-AI-015 asks for.
    const name = `Confirmed ${Date.now()}`
    await page.route("**/assets/models/app-config.json", (route) =>
      route.fulfill({
        contentType: "application/json",
        body: JSON.stringify({ model_id: "Hermes-3-Llama-3.2-3B-q4f16_1-MLC", model_list: [] }),
      }),
    )
    await page.route("**/vendor/webllm/web-llm.mjs", (route) =>
      route.fulfill({
        contentType: "text/javascript",
        body: `
          const projectName = ${JSON.stringify(name)}
          const delta = (part, reason) => ({ choices: [{ delta: part, finish_reason: reason || null, index: 0 }] })
          export async function CreateMLCEngine() {
            return {
              chat: { completions: { create(request) {
                const last = request.messages[request.messages.length - 1]
                const chunks = last.role === "user"
                  ? [delta({ content: "<tool_call>\\n" + JSON.stringify({ arguments: { project_name: projectName }, name: "create_project" }) + "\\n</tool_call>" }), delta({}, "stop")]
                  : [delta({ content: "Created " + projectName + "." }), delta({}, "stop")]
                return (async function* () { for (const c of chunks) { yield c } })()
              } } },
            }
          }
        `,
      }),
    )
    await page.addInitScript(() => {
      Object.defineProperty(window.navigator, "gpu", { value: {}, configurable: true })
    })

    await signInAsAdmin(page)
    await page.goto("/admin?section=assistant")
    await page.locator('form[action="/admin?action=assistant_mode"] button[type="submit"]').click()
    await expect(page.getByText("Read & write", { exact: true })).toBeVisible()

    const input = page.locator("[data-clara-as-input]")
    await expect(input).toBeEnabled({ timeout: 15000 })
    await input.fill(`Create a project named ${name}`)
    await input.press("Enter")

    // The payload is readable before anything is written, and nothing has been written yet.
    const dialog = page.locator("#clara-as-confirm")
    await expect(dialog).toBeVisible()
    await expect(dialog.locator("[data-clara-as-confirm-payload]")).toContainText(name)
    expect(await projectNames(page)).not.toContain(name)

    await dialog.locator("[data-clara-as-confirm-ok]").click()
    await expect(page.locator(".clara-as-tool").first()).toContainText("done")
    expect(await projectNames(page)).toContain(name)
  })

  test("the assistant page permits compiling WebAssembly", async ({ page }) => {
    // The engine compiles the model library it fetched from this origin, and CSP judges that
    // against script-src: with a bare 'self' every artifact is fine on disk and the model still
    // never loads (AI_Assistant_Design.md §5). Asserted here because a stripped source stays
    // invisible until someone waits on a multi-gigabyte install to notice it.
    await signInAsAdmin(page)
    const response = await page.goto("/admin?section=assistant")
    const csp = response?.headers()["content-security-policy"] ?? ""

    expect(csp).toContain("script-src 'self' 'wasm-unsafe-eval'")
    expect(csp).not.toContain("'unsafe-eval'")
  })

  test("an anonymous caller never reaches the endpoint", async ({ request }) => {
    const response = await request.post("/mcp", {
      headers: { Accept: "application/json", "Content-Type": "application/json" },
      data: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "tools/list", params: {} }),
    })
    expect(response.status()).toBe(403)
  })
})
