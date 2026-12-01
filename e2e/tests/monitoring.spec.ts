import type { Page } from "@playwright/test"
import { expect, test } from "./fixtures"

// The Control Panel's Monitoring section (REQ-UI-064): the left panel links it between Settings
// and Configuration Check, the first paint renders from the API's metrics and blocked-ips reads,
// and monitoring.js then polls this section's data region once per second while the page is
// visible — filling the stat cards, drawing the eight d3 small multiples, and re-rendering the
// blocked-IP table. Driven as the bootstrap administrator of `e2e/dev-stack.sh`.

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

test.describe("Monitoring in the Control Panel (REQ-UI-064)", () => {
  test.skip(!process.env.CLARA_WEB_URL, "CLARA_WEB_URL not set — no running web/ application to drive")

  test("links Monitoring between Settings and Configuration Check", async ({ page }) => {
    await signInAsAdmin(page)
    await page.locator('header a[href="/admin"]').click()
    const nav = page.locator("#clara-nav")
    const labels = await nav.getByRole("link").allInnerTexts()
    expect(labels.indexOf("Monitoring")).toBeGreaterThan(-1)
    expect(labels.indexOf("Monitoring")).toBe(labels.indexOf("Settings") + 1)
    // "Between Settings and Configuration Check" (REQ-UI-064), not directly before it: the
    // Assistant (DEV-AI-1) and Authentication Test (REQ-UI-047) follow Monitoring first.
    expect(labels.indexOf("Configuration Check")).toBeGreaterThan(labels.indexOf("Monitoring"))
  })

  test("renders the first paint and then polls: cards fill, charts draw, table shows its state", async ({ page }) => {
    const problems: string[] = []
    page.on("console", (message) => {
      if (message.type() === "error") problems.push(message.text())
    })

    await signInAsAdmin(page)
    await page.goto("/admin?section=monitoring")
    await expect(page.getByRole("heading", { level: 1, name: "Monitoring" })).toBeVisible()
    await expect(page.getByRole("button", { name: "Start Stress Test" })).toBeVisible()

    // First paint (server-rendered): the gauge cards answer from one snapshot, rates are em-dashed.
    await expect(page.locator('[data-clara-mon-stat="goroutines"]')).not.toBeEmpty()
    await expect(page.getByRole("heading", { level: 2, name: "Blocked IP addresses" })).toBeVisible()

    // The eight small multiples exist empty; the first tick draws a path into each.
    await expect(page.locator('[data-clara-mon-chart="rps"] svg path.clara-mon-line')).toHaveAttribute("d", /^M/)
    await expect(page.locator('[data-clara-mon-chart="throughput"] svg path.clara-mon-line')).toHaveAttribute("d", /^M/)

    // The chart period is configuration, not a window baked into the page (REQ-CFG-034), and the
    // intro sentence names the same number the script was handed.
    const minutes = await page.locator("[data-clara-mon-period-minutes]").getAttribute("data-clara-mon-period-minutes")
    expect(minutes).toMatch(/^[1-9]\d*$/)
    await expect(page.getByText(`The charts cover the last ${minutes} minutes`)).toBeVisible()

    // Polling took over: the freshness line names an update, and the two-sample rates appeared.
    await expect(page.locator("[data-clara-mon-updated]")).toContainText("Updated")
    await expect(page.locator('[data-clara-mon-stat="rps"]')).toHaveText(/^\d+\.\d$/)

    // Each chart's simplified y-axis labels the observed extrema in the displayed history.
    for (const chart of ["rps", "latency", "goroutines", "heap", "pool", "waits", "gc", "throughput"]) {
      const ticks = page.locator(`[data-clara-mon-chart="${chart}"] .clara-mon-axis-tick`)
      await expect(ticks).toHaveCount(2)
      await expect(ticks.locator("text")).toHaveCount(2)
      await expect(ticks.locator("text").first()).not.toBeEmpty()
      await expect(ticks.locator("text").last()).not.toBeEmpty()
    }

    // The blocked table: nothing on this stack is blocked, and the settings line says whether
    // limiting is on at all — "nothing blocked" stays distinguishable from "limiter off".
    await expect(page.locator("[data-clara-mon-blocked-body]")).toContainText(/No addresses are blocked\.|\d+\.\d+\.\d+\.\d+/)
    await expect(page.locator("[data-clara-mon-rate-settings]")).toContainText(/Rate limiting is (on|off)/)

    // The stress test is offered exactly while rate limiting is off, and says why when it is not
    // (REQ-UI-068, DEV-UI-29).
    const limited = /Rate limiting is on/.test(await page.locator("[data-clara-mon-rate-settings]").innerText())
    await expect(page.getByRole("button", { name: "Start Stress Test" })).toBeEnabled({ enabled: !limited })
    await expect(page.locator("[data-clara-mon-stress-rate-limited]")).toBeVisible({ visible: limited })

    // The failure line stays hidden while the API answers.
    await expect(page.locator("[data-clara-mon-failed]")).toBeHidden()

    expect(problems).toEqual([])
  })
})
