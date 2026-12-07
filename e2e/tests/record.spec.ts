import type { Page } from "@playwright/test"
import { expect, test } from "./fixtures"

// M5 exit criterion (Plan/Web_Implementation.md §6) — charter success criterion 2: a data-entry
// user creates, reads and updates values through the UI; a partially filled instrument stores
// only the entered values and clears exactly what the user cleared (REQ-UI-031, GD-14). On the
// way it drives what REQ-TECH-028 names for the record form: client-side (advisory) validation
// and branching feedback, and the client half of the page/data-region split (REQ-UI-044) — the
// dashboard rows and the per-field history are both data regions of their page's route.
// Driven as the bootstrap administrator of `e2e/dev-stack.sh`; every name is unique per run.

const ADMIN_EMAIL = "admin@example.org"
const ADMIN_PASSWORD = "clara-dev-481516-pw" // dev-stack.sh: "${stack_seed}-pw", development only
// The data API of the same stack, read once at the end to prove what was stored — the browser
// itself never talks to it (REQ-UI-002).
const API_URL = process.env.CLARA_API_URL ?? "http://127.0.0.1:8085"

async function signInAsAdmin(page: Page): Promise<void> {
  await page.goto("/login")
  await page.getByRole("radio", { name: "Local", exact: true }).check()
  await page.fill("#login-email", ADMIN_EMAIL)
  await page.fill("#login-password", ADMIN_PASSWORD)
  await page.locator('form[action="/login?action=credentials"] button[type="submit"]').click()
  await expect(page.locator('header a[href="/admin"]')).toBeVisible()
}

const success = (page: Page) => page.locator(".alert-success").last()

// The record page wires its behaviour — advisory hints, the required check, the history
// dialog — from module scripts that run once the document is parsed (record.js, form.js); an
// input or click that lands before them reaches no listener and is lost. They run before the
// document's load event, so a step that needs them after a navigation waits for that load.
const scriptsReady = (page: Page) => page.waitForLoadState("load")

async function addField(page: Page, fill: () => Promise<void>, name: string): Promise<void> {
  await page.getByRole("link", { name: "Add field" }).click()
  await page.fill("#field-name", name)
  await fill()
  await page.locator("#field-form button[type=submit]").click()
  await expect(success(page)).toContainText(`Field "${name}" added.`)
}

test.describe("data entry and the record view (M5)", () => {
  test.skip(!process.env.CLARA_WEB_URL, "CLARA_WEB_URL not set — no running web/ application to drive")

  test("create a participant, enter, read back and update values; partial saves store only what changed", async ({ page, request }) => {
    test.setTimeout(120_000)
    const tag = Date.now()
    const projectName = `M5 ${tag}`

    await signInAsAdmin(page)

    // --- a project with one instrument, mapped to baseline (§6.2) ---
    await page.locator('header a[href="/admin"]').click()
    // The Control Panel opens on Projects (REQ-UI-047); clicking its entry again would
    // reload the page under the next step.
    await expect(page.locator('#clara-nav a[href="/admin?section=projects"]')).toHaveAttribute("aria-current", "page")
    await page.locator("details.clara-create summary").click()
    await page.fill("#project-project_name", projectName)
    await page.selectOption("#project-organization", "OUS")
    await page.fill("#project-pi_name", "Principal Investigator")
    await page.fill("#project-pi_email", "pi@example.org")
    await page.locator('form[action*="action=create_project"] button[type="submit"]').click()
    await page.getByRole("link", { name: `Open ${projectName}` }).click()
    await expect(page).toHaveURL(/\/projects\/\d+\/setup$/)
    const projectUrl = page.url().replace(/\/setup$/, "")

    const matrix = page.locator('form.clara-mapping[data-arm="1"]')
    const pair = matrix.locator('input[data-pair="instrument|baseline_arm_1"]')
    if (!(await pair.isChecked())) {
      await pair.check()
      await matrix.locator("button[type=submit]").click()
      await expect(success(page)).toContainText("Instrument assignment of arm 1 saved.")
    }

    // Put an empty instrument first so identifier discovery must skip it (GD-8).
    await page.locator("#clara-nav").getByRole("link", { name: "Design" }).click()
    const instruments = page.locator("table.clara-design-instruments")
    await page.fill("#instrument-name", "empty_first")
    await page.locator('form[action*="action=add_instrument"] button[type="submit"]').click()
    await expect(success(page)).toContainText('Instrument "empty_first" added.')
    await instruments.locator('tr[data-instrument="empty_first"] button[aria-label="Move up"]').click()
    await expect(success(page)).toContainText("Order saved.")
    // --- the populated instrument: identifier, required integer, radio, branching dropdown, free text ---
    await instruments.getByRole("link", { name: "instrument", exact: true }).click()
    await addField(page, async () => page.fill("#field-label", "Record ID"), "record_id")
    await addField(page, async () => {
      await page.fill("#field-label", "Age")
      await page.selectOption("#field-validation", "integer")
      await page.fill("#field-min", "0")
      await page.fill("#field-max", "120")
      await page.check("#field-required")
    }, "age")
    await addField(page, async () => {
      await page.fill("#field-label", "Sex")
      await page.selectOption("#field-type", "radio")
      const codes = page.locator('input[name="choice_code[]"]')
      const labels = page.locator('input[name="choice_label[]"]')
      await codes.nth(0).fill("1")
      await labels.nth(0).fill("Male")
      await codes.nth(1).fill("2")
      await labels.nth(1).fill("Female")
    }, "sex")
    await addField(page, async () => {
      await page.fill("#field-label", "Pregnant")
      await page.selectOption("#field-type", "dropdown")
      const codes = page.locator('input[name="choice_code[]"]')
      const labels = page.locator('input[name="choice_label[]"]')
      await codes.nth(0).fill("0")
      await labels.nth(0).fill("No")
      await codes.nth(1).fill("1")
      await labels.nth(1).fill("Yes")
      await page.fill("#field-branching", '[baseline_arm_1][sex] = "2"')
    }, "preg")
    await addField(page, async () => page.fill("#field-label", "Notes"), "notes")
    await addField(page, async () => {
      await page.fill("#field-label", "Double age")
      await page.selectOption("#field-type", "calculated")
      await page.fill("#field-calculation", "[baseline_arm_1][age] * 2")
    }, "dbl")

    // --- the acting user needs a project token for data entry (§8.6, REQ-API-102) ---
    await page.locator("#clara-nav").getByRole("link", { name: "Members" }).click()
    await page.locator("#member-account").fill(ADMIN_EMAIL)
    await page.locator('form[action*="action=add_member"] button[type="submit"]').click()
    // The reveal arrives masked; Show (audited, REQ-AUD-033) puts the value on the page.
    await page.locator("[data-clara-token-show]").click()
    await expect(page.locator("[data-clara-token-hide]")).toBeVisible()
    const token = await page.locator("#clara-new-token").inputValue()

    // --- Record Status Dashboard: rows are the route's data region (REQ-UI-044) ---
    await page.locator("#clara-nav").getByRole("link", { name: "Record Status Dashboard" }).click()
    await expect(page.locator("[data-region='records']")).toContainText("No records yet.")
    // Manual naming mode (the project default, REQ-UI-052): the record ID is typed in.
    await page.fill("#new-record-id", "M5001")
    await page.getByRole("button", { name: "Create" }).click()
    await expect(page).toHaveURL(/\/records\/M5001/)
    await expect(page.locator(".clara-record-new")).toBeVisible()
    await scriptsReady(page)

    const form = page.locator("form[data-clara-record-form]")
    const field = (name: string) => form.locator(`[data-clara-field="${name}"]`)

    // The record identifier is displayed as the record name and is not an editable form value.
    await expect(page.locator("#f-record_id")).toHaveValue("M5001")
    await expect(page.locator("#f-record_id")).toHaveAttribute("readonly", "")
    await expect(page.locator("#f-record_id")).not.toHaveAttribute("name", /.+/)

    // Advisory validation (REQ-VAL-002): a hint, never a block.
    // The hint travels with its control, as a polite live region (§3.9, REQ-UI-092); the label
    // says the field is required, so its name does too.
    await expect(form.getByRole("textbox", { name: "Age (required)", exact: true })).toHaveAttribute("aria-describedby", /\bf-age-hint\b/)
    await expect(page.locator("#f-age-hint")).toHaveAttribute("aria-live", "polite")
    await page.fill("#f-age", "abc")
    await expect(field("age").locator("[data-clara-hint]")).toHaveText("Expected a whole number.")
    await page.fill("#f-age", "130")
    await expect(field("age").locator("[data-clara-hint]")).toContainText("maximum of 120")
    await page.fill("#f-age", "")

    // Branching (§8.4): Pregnant shows only while sex = Female.
    await expect(field("preg")).toBeHidden()
    await form.getByLabel("Female", { exact: true }).check()
    await expect(field("preg")).toBeVisible()
    await form.getByLabel("Male", { exact: true }).check()
    await expect(field("preg")).toBeHidden()
    await form.getByLabel("Female", { exact: true }).check()

    // Required fields are checked before submission, and a partial form may still be saved
    // (REQ-VAL-028, GD-14): the first click is held with the list, the second saves.
    await page.selectOption("#f-preg", "1")
    await page.fill("#f-notes", "first visit")
    await form.locator("[data-clara-save]").click()
    // The held save names the field by its label, as a link to it, and takes focus (§3.9).
    const warning = form.locator("[data-clara-required-warning]")
    await expect(warning).toBeFocused()
    await expect(warning.getByRole("link", { name: "Age", exact: true })).toBeVisible()
    await expect(field("age")).toHaveClass(/clara-field-missing/)
    await warning.getByRole("link", { name: "Age", exact: true }).click()
    await expect(page.locator("#f-age")).toBeFocused()
    await page.fill("#f-age", "42")
    await form.locator("[data-clara-save]").click()
    await expect(success(page)).toContainText("Record M5001 created")

    // Even a posted identifier value cannot rename a record through ordinary form submission.
    await page.locator("#f-record_id").evaluate((element) => {
      element.removeAttribute("readonly")
      element.setAttribute("name", "value[record_id]")
    })
    await page.fill("#f-record_id", "RENAMED")
    await form.locator("[data-clara-save]").click()
    await expect(success(page)).toContainText("Record M5001")
    await expect(page).toHaveURL(/\/records\/M5001/)
    await expect(page.locator("#f-record_id")).toHaveValue("M5001")

    // --- read back: the form opens with the stored values (§8.3) ---
    await page.reload()
    await expect(page.locator("#f-age")).toHaveValue("42")
    await expect(form.getByLabel("Female", { exact: true })).toBeChecked()
    await expect(page.locator("#f-preg")).toHaveValue("1")
    await expect(page.locator("#f-notes")).toHaveValue("first visit")
    // The calculated result comes back through the history like any value (REQ-VAL-036).
    await expect(page.locator("output#f-dbl")).toHaveText("84")
    // The record's table above the form draws this form's marker as the dashboard does below
    // (REQ-UI-082): the same colouring and tiles, marked as the open one.
    const ownMarker = page.locator('.clara-instrument-nav td[data-event="baseline_arm_1"][data-instrument="instrument"] a.clara-state-link')
    await expect(ownMarker).toHaveAttribute("aria-current", "page")
    await expect(ownMarker.locator("svg.counter")).toHaveClass("counter counter-blue counter-8")
    await expect(ownMarker.locator("svg.counter")).toHaveAttribute("data-lit", "9")

    // The dashboard derives "some data" (blue) from the stored values (§6.3), and its
    // cell opens this very form.
    await page.getByRole("link", { name: "← Record Status Dashboard" }).click()
    const someData = page.locator("[data-region='records'] [data-record='M5001'] [data-state]")
    await expect(someData).toHaveAttribute("data-state", "some_data")
    // Its counter shows how many of the counted fields hold a value (REQ-UI-081): age, sex, the
    // pregnancy question its branching shows and notes — not the identifier, not the
    // calculation — are all filled, so all nine tiles are on while the state stays blue.
    const someCounter = someData.locator("svg.counter")
    await expect(someCounter).toHaveAttribute("data-lit", "9")
    await expect(someCounter).toHaveClass("counter counter-blue counter-8")
    await expect(someData.locator("a")).toHaveAttribute("title", /Some data, 4 of 4 fields filled/)
    await someData.locator("a").click()
    await expect(page).toHaveURL(/\/records\/M5001\?event=baseline_arm_1&instrument=instrument$/)

    // --- update: change one value, clear one, leave the rest untouched ---
    // The dropdown offers the dashboard's four states in its order (§8.5).
    await expect(page.locator("#record-completion option")).toHaveText(["No data", "Some data", "Unverified", "Finished"])
    await page.fill("#f-age", "43")
    await page.fill("#f-notes", "")
    await page.selectOption("#record-completion", "unverified")
    await form.locator("[data-clara-save]").click()
    await expect(success(page)).toContainText("Record M5001 — instrument at baseline_arm_1 saved.")
    await expect(page.locator("#f-age")).toHaveValue("43")
    await expect(page.locator("#f-notes")).toHaveValue("")
    await expect(page.locator("output#f-dbl")).toHaveText("86")
    await expect(page.locator("#record-completion")).toHaveValue("unverified")

    // --- the dashboard shows the unverified assignment as yellow (§6.3) ---
    await page.getByRole("link", { name: "← Record Status Dashboard" }).click()
    const unverified = page.locator("[data-region='records'] [data-record='M5001'] [data-state]")
    await expect(unverified).toHaveAttribute("data-state", "unverified")
    // Notes was cleared: 3 of 4 is seven tiles of nine (REQ-UI-081).
    await expect(unverified.locator("svg.counter")).toHaveClass("counter counter-yellow counter-6")
    await expect(unverified.locator("a")).toHaveAttribute("title", /Unverified, 3 of 4 fields filled/)
    // The export writes REDCap's code for it, 1 (REQ-API-134).
    const unverifiedExport = await request.post(`${API_URL}/api/`, {
      form: { token, content: "record", action: "export", format: "json", type: "flat", "records[0]": "M5001" },
    })
    expect(unverifiedExport.ok()).toBeTruthy()
    const unverifiedRows = (await unverifiedExport.json()) as Array<Record<string, string>>
    expect(unverifiedRows.find((r) => r.redcap_event_name === "baseline_arm_1")?.instrument_complete).toBe("1")
    await unverified.locator("a").click()
    await expect(page).toHaveURL(/\/records\/M5001\?event=baseline_arm_1&instrument=instrument$/)

    // --- verified: the same form is marked finished ---
    await page.selectOption("#record-completion", "finished")
    await form.locator("[data-clara-save]").click()
    await expect(success(page)).toContainText("Record M5001 — instrument at baseline_arm_1 saved.")
    await expect(page.locator("#record-completion")).toHaveValue("finished")

    // Per-field history (§8.3, REQ-UI-026): the route's `history` region in a read-only modal.
    await scriptsReady(page)
    await field("age").locator("[data-clara-history]").click()
    const history = page.locator("#clara-history")
    await expect(history).toBeVisible()
    await expect(history.locator("tbody tr")).toHaveCount(2)
    await expect(history.locator("tbody tr").first()).toContainText("42 → 43")
    await history.getByRole("button", { name: "Close" }).click()

    // --- the dashboard shows the user's completion assignment as green (§6.3) ---
    await page.getByRole("link", { name: "← Record Status Dashboard" }).click()
    const cell = page.locator("[data-region='records'] [data-record='M5001'] [data-state]")
    await expect(cell).toHaveAttribute("data-state", "finished")
    // Still 3 of 4: seven tiles of nine, and one stays off however close the share comes
    // (REQ-UI-081).
    await expect(cell.locator("svg.counter")).toHaveAttribute("data-lit", "7")
    await expect(cell.locator("svg.counter")).toHaveClass("counter counter-green counter-6")
    await expect(cell.locator("a")).toHaveAttribute("title", /Finished, 3 of 4 fields filled/)

    // --- what is stored: the cleared value is gone, the untouched ones are intact (GD-14) ---
    const exported = await request.post(`${API_URL}/api/`, {
      form: { token, content: "record", action: "export", format: "json", type: "flat", "records[0]": "M5001" },
    })
    expect(exported.ok()).toBeTruthy()
    const rows = (await exported.json()) as Array<Record<string, string>>
    const row = rows.find((r) => r.redcap_event_name === "baseline_arm_1") ?? {}
    expect(row.age).toBe("43")
    expect(row.sex).toBe("2")
    expect(row.preg).toBe("1")
    expect(row.notes).toBe("")

    // --- a scoped delete keeps the participant (§8.7) ---
    await page.goto(`${projectUrl}/records/M5001`)
    await page.locator('.clara-record-delete button[data-scope="instrument"]').click()
    await page.locator("#clara-confirm [data-clara-confirm-ok]").click()
    await expect(success(page)).toContainText("were deleted from record M5001")
    await expect(page.locator("#f-age")).toHaveValue("")
    await expect(page.locator("#f-record_id")).toHaveValue("M5001")
  })
})
