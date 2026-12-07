import type { Locator, Page } from "@playwright/test"
import { expect, test } from "./fixtures"

// Piping — values in field texts (REQ-UI-093, User_Interface_Design.md §8.2). A label names
// other fields in the branching grammar, and the record view shows their values in its place:
// a field of the form on screen follows its input as the user types, a field of another
// instrument reads the record as stored, and bracketed text that names no field stays as
// written. The design comes in as two REDCap dictionaries (REQ-UI-053), as in
// branching-record.spec.ts. Driven as the bootstrap administrator of `e2e/dev-stack.sh`.

const ADMIN_EMAIL = "admin@example.org"
const ADMIN_PASSWORD = "clara-dev-481516-pw" // dev-stack.sh: "${stack_seed}-pw", development only

const HEADER =
  '"Variable / Field Name","Form Name","Section Header","Field Type","Field Label","Choices, Calculations, OR Slider Labels","Field Note","Text Validation Type OR Show Slider Number","Text Validation Min","Text Validation Max",Identifier?,"Branching Logic (Show field only if...)","Required Field?","Custom Alignment","Question Number (surveys only)","Matrix Group Name","Matrix Ranking?","Field Annotation"\n'

type Column = { choices?: string; validation?: string; branching?: string }

const quote = (value: string) => '"' + value.replaceAll('"', '""') + '"'

// One dictionary row: name, form, section, type, label, choices, note, validation, min, max,
// identifier, branching, then the six columns this spec leaves empty.
const row = (name: string, form: string, type: string, label: string, column: Column = {}) =>
  [name, form, "", type, quote(label), quote(column.choices ?? ""), "", column.validation ?? "", "", "", "",
    quote(column.branching ?? ""), "", "", "", "", "", ""].join(",") + "\n"

// The intake form: `summary` names fields of this same form, in every way a value can read.
const INTAKE =
  HEADER +
  row("pid", "intake", "text", "Participant ID") +
  row("age", "intake", "text", "Age", { validation: "integer" }) +
  row("sex", "intake", "radio", "Sex", { choices: "1, Male | 2, Female" }) +
  row("consent", "intake", "yesno", "Consent given") +
  row("symptoms", "intake", "checkbox", "Symptoms", { choices: "1, Cough | 2, Fever" }) +
  row("summary", "intake", "text", "Age [age], sex [sex], consent [consent], symptoms [symptoms], cough [symptoms(1)], weight [kg]")

// The follow-up form names intake's fields: their values come from the record as stored.
const FOLLOWUP =
  HEADER +
  row("fu_note", "followup", "text", "Baseline age [baseline_arm_1][age], sex [baseline_arm_1][sex]")

async function signInAsAdmin(page: Page): Promise<void> {
  await page.goto("/login")
  await page.getByRole("radio", { name: "Local", exact: true }).check()
  await page.fill("#login-email", ADMIN_EMAIL)
  await page.fill("#login-password", ADMIN_PASSWORD)
  await page.locator('form[action="/login?action=credentials"] button[type="submit"]').click()
  await expect(page.locator('header a[href="/admin"]')).toBeVisible()
}

const success = (page: Page) => page.locator(".alert-success").last()

/** A fresh project carrying both dictionaries at baseline, the admin a member with a token. */
async function setUpProject(page: Page, projectName: string): Promise<void> {
  await signInAsAdmin(page)
  await page.locator('header a[href="/admin"]').click()
  // The Control Panel opens on Projects (REQ-UI-047).
  await expect(page.locator('#clara-nav a[href="/admin?section=projects"]')).toHaveAttribute("aria-current", "page")
  await page.locator("details.clara-create summary").click()
  await page.fill("#project-project_name", projectName)
  await page.selectOption("#project-organization", "OUS")
  await page.fill("#project-pi_name", "Principal Investigator")
  await page.fill("#project-pi_email", "pi@example.org")
  await page.locator('form[action*="action=create_project"] button[type="submit"]').click()
  await page.getByRole("link", { name: `Open ${projectName}` }).click()
  await expect(page).toHaveURL(/\/projects\/\d+\/setup$/)

  // The first field of the first file becomes the record identifier, in the empty first
  // instrument the new project carries (GD-8).
  await page.locator("#clara-nav").getByRole("link", { name: "Design" }).click()
  await page.setInputFiles("#import-files", [
    { name: "a_intake.csv", mimeType: "text/csv", buffer: Buffer.from(INTAKE) },
    { name: "b_followup.csv", mimeType: "text/csv", buffer: Buffer.from(FOLLOWUP) },
  ])
  await page.getByRole("button", { name: "Preview" }).click()
  await expect(page.locator("[data-clara-import-problems]")).toHaveCount(0)
  await page.getByRole("button", { name: "Import", exact: true }).click()
  await expect(success(page)).toContainText("instruments created: 2")

  await page.locator("#clara-nav").getByRole("link", { name: "Setup" }).click()
  const matrix = page.locator('form.clara-mapping[data-arm="1"]')
  for (const name of ["instrument", "intake", "followup"]) {
    const pair = matrix.locator(`input[data-pair="${name}|baseline_arm_1"]`)
    if (!(await pair.isChecked())) await pair.check()
  }
  await matrix.locator("button[type=submit]").click()
  await expect(success(page)).toContainText("Instrument assignment of arm 1 saved.")

  await page.locator("#clara-nav").getByRole("link", { name: "Members" }).click()
  await page.locator("#member-account").fill(ADMIN_EMAIL)
  await page.locator('form[action*="action=add_member"] button[type="submit"]').click()
}

/** Opens a new participant on the intake form, from the Record Status Dashboard. */
async function openNewOnIntake(page: Page, record: string): Promise<void> {
  await page.locator("#clara-nav").getByRole("link", { name: "Record Status Dashboard" }).click()
  await page.fill("#new-record-id", record)
  await page.getByRole("button", { name: "Create" }).click()
  await expect(page).toHaveURL(new RegExp(`/records/${record}`))
  await openInstrument(page, "intake")
}

async function openInstrument(page: Page, name: string): Promise<void> {
  await page.locator(`.clara-instrument-nav td[data-instrument="${name}"] a.clara-state-link`).first().click()
  await expect(page.locator("form[data-clara-record-form]")).toHaveAttribute("data-instrument", name)
}

const form = (page: Page) => page.locator("form[data-clara-record-form]")
const field = (page: Page, name: string) => form(page).locator(`[data-clara-field="${name}"]`)
const choice = (page: Page, name: string, label: string): Locator =>
  field(page, name).getByLabel(label, { exact: true })
// The piped value of one reference in a field's label.
const piped = (page: Page, name: string, ref: string, event = "") =>
  field(page, name).locator(`.clara-piped[data-clara-pipe-event="${event}"][data-clara-pipe-field="${ref}"]`).first()

test.describe("values in field texts (REQ-UI-093)", () => {
  test.skip(!process.env.CLARA_WEB_URL, "CLARA_WEB_URL not set — no running web/ application to drive")

  test("a label follows this form's inputs and reads other instruments as stored", async ({ page }) => {
    test.setTimeout(120_000)
    await setUpProject(page, `Piping ${Date.now()}`)
    await openNewOnIntake(page, "PP001")

    // Nothing entered: the blank line; a bracket naming no field stays as written.
    await expect(piped(page, "summary", "age")).toHaveText("______")
    await expect(field(page, "summary")).toContainText("weight [kg]")

    // Every way a value reads, as the user enters it (§8.2).
    await page.fill("#f-age", "42")
    await expect(piped(page, "summary", "age")).toHaveText("42")
    await choice(page, "sex", "Female").check()
    await expect(piped(page, "summary", "sex")).toHaveText("Female")
    await choice(page, "consent", "Yes").check()
    await expect(piped(page, "summary", "consent")).toHaveText("Yes")
    await expect(piped(page, "summary", "symptoms___1")).toHaveText("Unchecked")
    await choice(page, "symptoms", "Cough").check()
    await choice(page, "symptoms", "Fever").check()
    await expect(piped(page, "summary", "symptoms")).toHaveText("Cough, Fever")
    await expect(piped(page, "summary", "symptoms___1")).toHaveText("Checked")
    await page.fill("#f-age", "")
    await expect(piped(page, "summary", "age")).toHaveText("______")
    await page.fill("#f-age", "43")
    await form(page).locator("[data-clara-save]").click()
    await expect(success(page)).toContainText("Record PP001")

    // Reopened, the stored values stand in the text before anything is touched.
    await expect(piped(page, "summary", "age")).toHaveText("43")
    await expect(piped(page, "summary", "symptoms")).toHaveText("Cough, Fever")

    // Another instrument reads the record as stored.
    await openInstrument(page, "followup")
    await expect(piped(page, "fu_note", "age", "baseline_arm_1")).toHaveText("43")
    await expect(piped(page, "fu_note", "sex", "baseline_arm_1")).toHaveText("Female")
  })
})
