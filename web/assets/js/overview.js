// The project Overview's completeness tile (REQ-UI-094, User_Interface_Design.md §6.1).
//
// The page renders the tile empty; this module reads the Overview route's own region as
// newline-delimited JSON (REQ-UI-044) — the API's project completeness count (REQ-API-194),
// a running total per chunk of records and then the end line — and shows the share of the
// counted fields that hold a value. While the count runs the tile says how many records are
// counted so far; a stream that ends without its end line is a failed count, said as such,
// never shown as a total. No UI string lives here (REQ-UI-045).

import { ready, t } from "../app.js"

// Floored, so 100 % only ever means every counted field is filled.
const percentOf = (filled, visible) => Math.floor((100 * filled) / visible)

const show = (tile, value, detail) => {
  tile.querySelector(".clara-completeness-value").textContent = value
  tile.querySelector(".clara-completeness-detail").textContent = detail
}

const showTotal = (tile, total) => {
  if (total.visible === 0) {
    show(tile, "–", t("project.completeness.none"))
    return
  }
  show(tile, percentOf(total.filled, total.visible) + " %", t("project.completeness.count", {
    filled: total.filled,
    visible: total.visible,
    records: total.records,
  }))
  tile.dataset.filled = String(total.filled)
  tile.dataset.visible = String(total.visible)
}

// Reads the stream line by line; resolves to the end line, or null when the stream broke off.
async function readCount(source, onProgress) {
  const response = await fetch(source, { headers: { Accept: "application/x-ndjson" }, credentials: "same-origin" })
  if (!response.ok || !(response.headers.get("Content-Type") || "").startsWith("application/x-ndjson")) {
    return null
  }
  const reader = response.body.pipeThrough(new TextDecoderStream()).getReader()
  let tail = ""
  for (;;) {
    const { value, done } = await reader.read()
    if (done) return null
    const lines = (tail + value).split("\n")
    tail = lines.pop()
    const items = lines.filter((line) => line.trim() !== "").map((line) => JSON.parse(line))
    const end = items.find((item) => item.end === true)
    if (end) return end
    if (items.length > 0) onProgress(items[items.length - 1])
  }
}

ready(() => {
  const tile = document.querySelector("[data-clara-completeness]")
  if (!tile) return
  const progress = (line) => show(tile, "–", t("project.completeness.counting", { records: line.records }))
  readCount(tile.dataset.claraCompleteness, progress)
    .catch(() => null)
    .then((end) => {
      tile.dataset.counted = end ? "complete" : "failed"
      if (end) {
        showTotal(tile, end)
      } else {
        show(tile, "–", t("project.completeness.failed"))
      }
    })
})
