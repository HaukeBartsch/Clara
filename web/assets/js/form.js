// The behaviour every instrument form shares — the record view's data-entry form (§8) and
// the public survey page (§8.8) render one instrument the same way (views/partials/
// form-fields.php) and run the same client code over it, so the two cannot diverge
// (REQ-UI-045, User_Interface_Design.md §8.4). Nothing here changes what a form submits:
// the submission policy (GD-14) travels in the form's `was[…]` fields and is applied
// server-side, so it holds without this module too.
//
// 1. Branching (§8.4, GD-13): the shared evaluator of branching.js shows and hides fields —
//    and the instrument itself — while their logic is true; re-run on every change.
//    Display-only: a hidden field is still submitted as it stands (DEV-VAL-5). A reference
//    written without an event names this form's event (DEV-VAL-13), so `[field]` on a form
//    at event B reads `[B][field]`. A reference to a field of this form reads its input; any
//    other reads the current value the server put in the record-context block, with its field's `choices` beside it, so a label
//    constant and a bare choice reference read as they would on the field's own form
//    (Data_Validation_Design.md §7.3). A form that knows only its own fields (the survey
//    page) sets `anyEvent`, so a reference to one of them reads the input whatever event it
//    names. A checkbox box `[field___code]` — or REDCap's `[field(code)]` — reads 1 while
//    checked and 0 otherwise, as REDCap reads it (REQ-DB-042, REQ-VAL-044): the boxes of this
//    form are known from its markup, those elsewhere from the record context's `boxes`.
// 2. Advisory validation (REQ-VAL-002): type, min/max, date format and registry pattern
//    hints as the user types; the API decides (REQ-VAL-001).
// 3. Required fields (REQ-VAL-028): a submit with visible required fields empty is held
//    once with the list — a checkbox is empty while none of its boxes is checked; the second
//    click saves anyway — partial records are first-class (GD-14, ASM-VAL-3). The list names
//    each field by its label, as a link to it, and takes focus (§3.9, REQ-UI-092).
// 4. Small things: clearing a radio, the browser timezone for date values (GD-16), and the
//    "now" shortcut beside a date/date-time field (REQ-UI-072).
// 5. Piping (REQ-UI-093, §8.2): a reference in a field text that names a field of this form
//    follows its input. The server rendered every reference; only these change on the page.

import { compileBranching } from "./branching.js"
import { el, t } from "../app.js"

// --- shared state ---

export const readContext = () => {
  const block = document.querySelector("script[data-clara-record-context]")
  try {
    return block ? JSON.parse(block.textContent || "{}") : {}
  } catch (error) {
    return {}
  }
}

export const fieldValue = (form, wrapper) => {
  const name = wrapper.dataset.claraField
  const control = form.elements.namedItem("value[" + name + "]")
  if (control) return control.value ?? ""
  return wrapper.dataset.claraValue ?? ""
}

// One checkbox box (REQ-DB-042): an input while editable, a marked span when read-only.
const boxValue = (box) => (box.type === "checkbox" ? (box.checked ? "1" : "") : box.dataset.claraValue ?? "")

// --- 1. branching ---

function compile(source) {
  if (!source) return null
  try {
    return compileBranching(source)
  } catch (error) {
    return null // a malformed expression shows the item: never hide data by accident
  }
}

export function wireBranching(form, context) {
  const fields = new Map()
  for (const wrapper of form.querySelectorAll("[data-clara-field]")) {
    fields.set(wrapper.dataset.claraField, wrapper)
  }
  const boxes = new Map()
  for (const box of form.querySelectorAll("[data-clara-choice]")) {
    boxes.set(box.dataset.claraChoice, box)
  }
  const onForm = (event) => context.anyEvent || (event || context.event) === context.event

  const env = {
    value: (event, field) => {
      const ev = event || context.event
      if (onForm(event) && boxes.has(field)) return boxValue(boxes.get(field))
      if (onForm(event) && fields.has(field)) return fieldValue(form, fields.get(field))
      return (context.values || {})[ev + "|" + field] ?? ""
    },
    choices: (event, field) => {
      if (onForm(event) && boxes.has(field)) return boxes.get(field).dataset.claraChoices || ""
      if (onForm(event) && fields.has(field)) return fields.get(field).dataset.claraChoices || ""
      return (context.choices || {})[field] ?? ""
    },
    isBox: (event, field) => (onForm(event) && boxes.has(field)) || (context.boxes || []).includes(field),
  }

  const governed = []
  for (const wrapper of fields.values()) {
    const program = compile(wrapper.dataset.claraBranching)
    if (program) governed.push({ node: wrapper, program })
  }
  const instruments = []
  for (const item of document.querySelectorAll(".clara-instrument-nav [data-clara-branching]")) {
    const program = compile(item.dataset.claraBranching)
    if (program) instruments.push({ node: item, program, name: item.dataset.claraInstrument })
  }
  const notice = document.querySelector("[data-clara-instrument-hidden]")

  const evaluate = () => {
    for (const { node, program } of governed) {
      node.classList.toggle("d-none", !program.evaluate(env))
    }
    for (const { node, program, name } of instruments) {
      const shown = program.evaluate(env)
      node.classList.toggle("d-none", !shown && name !== form.dataset.instrument)
      if (name === form.dataset.instrument) {
        // A hidden instrument hides all of its fields (REQ-VAL-040).
        form.classList.toggle("d-none", !shown)
        if (notice) notice.classList.toggle("d-none", shown)
      }
    }
  }

  form.addEventListener("input", evaluate)
  form.addEventListener("change", evaluate)
  evaluate()
}

// --- 2. advisory validation ---

const INTEGER = /^-?[0-9]+$/
const FLOAT = /^[+-]?[0-9]+(\.[0-9]+)?$/
// A stored value comes back canonical — wall time plus the collection offset (§4.1) — and
// the API accepts it unchanged, so the hint must too.
const CANONICAL_DATE = /^\d{4}-\d{2}-\d{2}( \d{2}:\d{2})?[+-]\d{2}:\d{2}$/

function formatPattern(format) {
  const tokens = { Y: "\\d{4}", m: "\\d{1,2}", d: "\\d{1,2}", H: "\\d{1,2}", i: "\\d{2}" }
  let source = ""
  for (const ch of format) {
    source += tokens[ch] ?? ch.replace(/[.*+?^${}()|[\]\\]/g, "\\$&")
  }
  return new RegExp("^" + source + "$")
}

function registryPattern(pattern) {
  try {
    return new RegExp("^(?:" + pattern + ")$", "u")
  } catch (error) {
    return null // an RE2 construct JavaScript does not know: no hint rather than a wrong one
  }
}

function hintFor(wrapper, value) {
  if (value === "") return ""
  const type = wrapper.dataset.claraValidation || ""
  const { claraMin: min, claraMax: max, claraFormat: format, claraPattern: pattern } = wrapper.dataset

  if (type === "integer" || type === "floating point") {
    if (!(type === "integer" ? INTEGER : FLOAT).test(value)) return t(type === "integer" ? "record.hint.integer" : "record.hint.float")
    if (min !== undefined && min !== "" && Number(value) < Number(min)) return t("record.hint.min", { min })
    if (max !== undefined && max !== "" && Number(value) > Number(max)) return t("record.hint.max", { max })
    return ""
  }
  if ((type === "date" || type === "datetime") && format) {
    return formatPattern(format).test(value) || CANONICAL_DATE.test(value) ? "" : t("record.hint.format", { format })
  }
  if (pattern) {
    const re = registryPattern(pattern)
    return re && !re.test(value) ? t("record.hint.pattern") : ""
  }
  return ""
}

export function wireHints(form) {
  const check = (event) => {
    const wrapper = event.target.closest?.("[data-clara-field]")
    if (!wrapper || wrapper.dataset.claraType !== "text") return
    const hint = wrapper.querySelector("[data-clara-hint]")
    if (!hint) return
    // The hint is a polite live region (§3.9): written only when it changes, so a screen
    // reader announces a new hint once rather than on every keystroke.
    const text = hintFor(wrapper, fieldValue(form, wrapper))
    if (hint.textContent !== text) hint.textContent = text
  }
  form.addEventListener("input", check)
  form.addEventListener("change", check)
}

// --- 3. required fields ---

// The field's first control: where a link in the warning sends focus.
const firstControl = (wrapper) => wrapper.querySelector("input:not([type=hidden]), select, textarea")

// The warning's sentence with each missing field as a link to it, named by its label (§3.9);
// the translation keeps {fields} where the list goes, as login.php's {link} does.
const missingList = (missing) => {
  const [before, after = ""] = t("record.required_missing").split("{fields}")
  const links = missing.flatMap((wrapper, index) => {
    const control = firstControl(wrapper)
    const label = wrapper.dataset.claraLabel || wrapper.dataset.claraField
    const link = control
      ? el("a", { href: control.id ? "#" + control.id : "#", class: "alert-link" }, label)
      : el("span", null, label)
    if (control) {
      link.addEventListener("click", (event) => {
        event.preventDefault()
        control.focus()
      })
    }
    return index === 0 ? [link] : [", ", link]
  })
  return [before, ...links, after]
}

export function wireRequired(form) {
  const warning = form.querySelector("[data-clara-required-warning]")
  if (!warning) return
  let heldFor = null

  form.addEventListener("submit", (event) => {
    for (const marked of form.querySelectorAll(".clara-field-missing")) marked.classList.remove("clara-field-missing")
    const missing = []
    for (const wrapper of form.querySelectorAll("[data-clara-required='1']")) {
      if (wrapper.closest(".d-none")) continue // hidden by branching: not asked for
      const boxes = [...wrapper.querySelectorAll("input[type=checkbox][data-clara-choice]")]
      if (boxes.length > 0) {
        if (!boxes.some((box) => box.checked)) missing.push(wrapper)
        continue
      }
      if (!form.elements.namedItem("value[" + wrapper.dataset.claraField + "]")) continue
      if (fieldValue(form, wrapper) === "") missing.push(wrapper)
    }
    const signature = missing.map((wrapper) => wrapper.dataset.claraField).join(",")
    if (missing.length === 0 || heldFor === signature) {
      warning.classList.add("d-none")
      return
    }
    // Held once: the user sees what is missing and may save the partial form on the next click.
    event.preventDefault()
    heldFor = signature
    warning.replaceChildren(...missingList(missing))
    warning.classList.remove("d-none")
    for (const wrapper of missing) wrapper.classList.add("clara-field-missing")
    // Focus reads the list once, where the user acts next (§3.9); it carries no role="alert".
    warning.focus()
  })
}

// --- 4. small things ---

export function wireRadioReset(form) {
  for (const button of form.querySelectorAll("[data-clara-reset]")) {
    button.classList.remove("d-none")
    button.addEventListener("click", () => {
      const scope = button.closest("tr, [role=radiogroup]")
      for (const radio of scope.querySelectorAll("input[type=radio]")) radio.checked = false
      form.dispatchEvent(new Event("change", { bubbles: true }))
    })
  }
}

// --- 5. date controls ---

const two = (n) => String(n).padStart(2, "0")

/** The current date-time in a field's own format tokens — `Y-m-d`, `Y-m-d H:i` (REQ-UI-072). */
const nowIn = (format) => {
  const now = new Date()
  const parts = { Y: String(now.getFullYear()), m: two(now.getMonth() + 1), d: two(now.getDate()), H: two(now.getHours()), i: two(now.getMinutes()) }
  return format.replace(/[YmdHi]/g, (token) => parts[token])
}

/**
 * The today/now button beside a date/date-time input (REQ-UI-072): it fills the control with the
 * current date — and the time, for a `datetime-local` — in the format the field validates
 * against, which a text field with a non-default format needs as much as the native control.
 * The button ships hidden (a form without this module offers nothing it cannot do) and is
 * revealed here; writing through the input's own events keeps branching and the advisory hints
 * (§8.4) reading the new value as they read a typed one.
 */
export function wireDateNow(form) {
  for (const button of form.querySelectorAll("[data-clara-now]")) {
    button.classList.remove("d-none")
    button.addEventListener("click", () => {
      const input = button.closest(".clara-date")?.querySelector("input")
      if (!input) return
      // A native control takes its value form from its type; a text field with another format is
      // filled in that format, the one its hint validates against (on the wrapper, §8.4).
      const formats = { date: "Y-m-d", "datetime-local": "Y-m-d H:i" }
      input.value = nowIn(formats[input.type] ?? button.closest("[data-clara-field]")?.dataset.claraFormat ?? "Y-m-d")
      input.dispatchEvent(new Event("input", { bubbles: true }))
      input.dispatchEvent(new Event("change", { bubbles: true }))
    })
  }
}

/** The browser's timezone into the form's `tz` field — the collection zone of its dates. */
export function fillTimezone(form) {
  const zone = form.querySelector("[data-clara-tz]")
  if (!zone) return
  try {
    zone.value = Intl.DateTimeFormat().resolvedOptions().timeZone || ""
  } catch (error) {
    zone.value = "" // the API falls back to APP_TIMEZONE (REQ-VAL-041)
  }
}

// --- 5. piping ---

const BLANK = "______" // an empty value in a field text (REQ-UI-093), the same in every language

// A choice's label from the field's `code$label##…` choices, or null when the code is none of them.
const choiceLabel = (encoded, code) => {
  const pair = (encoded || "").split("##").find((entry) => entry.slice(0, entry.indexOf("$")) === code && entry.includes("$"))
  return pair === undefined ? null : pair.slice(pair.indexOf("$") + 1)
}

// How a value reads in a text — the mirror of Piping::show: a box as checked or unchecked, a
// whole checkbox as the labels of its checked boxes, yes/no in the interface language, a choice
// as its label, anything else as entered.
const pipedText = (form, wrapper, box) => {
  if (box) return t(boxValue(box) === "1" ? "record.pipe.checked" : "record.pipe.unchecked")
  if (wrapper.dataset.claraType === "checkbox") {
    return [...wrapper.querySelectorAll("[data-clara-choice]")]
      .filter((each) => boxValue(each) === "1")
      .map((each) => choiceLabel(each.dataset.claraChoices, "1") ?? "")
      .join(", ")
  }
  const value = fieldValue(form, wrapper)
  if (value === "") return ""
  if (wrapper.dataset.claraType === "yesno" && (value === "1" || value === "0")) return t(value === "1" ? "record.yes" : "record.no")
  return choiceLabel(wrapper.dataset.claraChoices, value) ?? value
}

export function wirePiping(form, context) {
  const fields = new Map([...form.querySelectorAll("[data-clara-field]")].map((wrapper) => [wrapper.dataset.claraField, wrapper]))
  const boxes = new Map([...form.querySelectorAll("[data-clara-choice]")].map((box) => [box.dataset.claraChoice, box]))
  // The evaluator's rule (§8.4): no event, or this form's — any event on the survey page.
  const onForm = (event) => context.anyEvent || (event || context.event) === context.event

  const live = [...form.querySelectorAll("[data-clara-pipe-field]")]
    .map((span) => {
      const name = span.dataset.claraPipeField
      if (!onForm(span.dataset.claraPipeEvent)) return null
      if (boxes.has(name)) return { span, wrapper: boxes.get(name).closest("[data-clara-field]"), box: boxes.get(name) }
      return fields.has(name) ? { span, wrapper: fields.get(name), box: null } : null
    })
    .filter((entry) => entry !== null && entry.wrapper !== null)
  if (live.length === 0) return

  // Only after an edit: until then the server's text stands — a stored date keeps its offset.
  const update = () => {
    for (const { span, wrapper, box } of live) {
      const text = pipedText(form, wrapper, box) || BLANK
      if (span.textContent !== text) span.textContent = text
    }
  }
  form.addEventListener("input", update)
  form.addEventListener("change", update)
}
