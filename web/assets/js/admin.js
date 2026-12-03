// The administration pages' behaviour — the Control Panel (§5) and the project page's
// Members / Roles / Groups (§5.3–§5.5), plus the Copy of the account page's Project tokens
// (§2.8). One module for that logical section (REQ-UI-045); no UI string lives here — every
// label comes from the injected data-i18n block (REQ-UI-008).
//
// 1. Confirmations (§3.5): a form carrying data-clara-confirm="<consequence>" opens a
//    Bootstrap modal stating it; only the modal's confirm button submits the form, so the
//    CSRF token rides with the confirm click like every other mutation (§3.3).
// 2. Copy (§3.5): a button carrying data-clara-copy="<selector>" copies that element's value
//    — a shown project token.
// 3. Reopening (§6.7/§6.8): a server-rendered modal carrying data-clara-autoshow opens on load —
//    the commit dialog after a refused commit, the breaking-change question after a save the
//    API sent back for acknowledgement.
// 4. Naming prefill (§5.2): on the Projects form the hidden participant name pattern follows
//    the project name — uppercased, spaces to underscores, plus a three-digit counter suffix.
//    An edit's stored pattern is left alone (ControlPanelController::derivedPattern mirrors
//    the rule for a create without JavaScript).
// 5. Account search (§5.3, §5.6): a field carrying data-clara-account-search="<page path>"
//    and data-clara-account-min="<n>" asks that page's data region for accounts matching what
//    is typed (`q`), once at least n characters are there and a quarter second after typing
//    stops, and offers them in its <datalist> to pick from — the Members add form's enabled
//    non-members, the Audits user filter's accounts. The suggestions only help: the form sends
//    the username or address in the field, and the server resolves it.
// 6. Typed confirmation (§6.5, REQ-UI-084): a field carrying data-clara-typed-confirm="<word>"
//    keeps its form's submit button disabled until it holds exactly that word — deleting a
//    project. The field's own required/pattern hold the submit without JavaScript, and the
//    server checks the word again; this only shows the state while typing.

import { el, fetchJson, ready, t } from "../app.js"

let modal = null
let pending = null

function confirmModal() {
  if (modal) return modal

  const message = el("p", { class: "mb-0", "data-clara-confirm-message": "" })
  const cancel = el("button", { type: "button", class: "btn btn-sm btn-outline-secondary", "data-bs-dismiss": "modal" }, t("action.cancel"))
  const ok = el("button", { type: "button", class: "btn btn-sm btn-danger", "data-clara-confirm-ok": "" }, t("admin.confirm.ok"))
  const root = el("div", { class: "modal fade", tabindex: "-1", "aria-hidden": "true", id: "clara-confirm" }, [
    el("div", { class: "modal-dialog modal-dialog-centered" }, [
      el("div", { class: "modal-content" }, [
        el("div", { class: "modal-header" }, [el("h2", { class: "modal-title h6" }, t("admin.confirm.title"))]),
        el("div", { class: "modal-body" }, [message]),
        el("div", { class: "modal-footer" }, [cancel, ok]),
      ]),
    ]),
  ])
  document.body.appendChild(root)

  ok.addEventListener("click", () => {
    const form = pending
    pending = null
    if (!form) return
    form.dataset.claraConfirmed = "1"
    form.requestSubmit()
  })

  modal = { root, message, instance: window.bootstrap.Modal.getOrCreateInstance(root) }
  return modal
}

function askFirst(event) {
  const form = event.target
  if (!(form instanceof HTMLFormElement) || !form.dataset.claraConfirm) return
  if (form.dataset.claraConfirmed === "1") return

  event.preventDefault()
  const dialog = confirmModal()
  dialog.message.textContent = form.dataset.claraConfirm
  pending = form
  dialog.instance.show()
}

async function copyFrom(selector) {
  const source = document.querySelector(selector)
  const text = source ? (source.value ?? source.textContent ?? "") : ""
  if (text === "") return false
  if (navigator.clipboard && window.isSecureContext) {
    await navigator.clipboard.writeText(text)
    return true
  }
  // Plain-HTTP development stacks have no async clipboard: select and copy instead.
  if (source.select) source.select()
  return document.execCommand("copy")
}

// The project-name-derived pattern: upper case, spaces to underscores, three-digit counter.
async function suggestAccounts(field, list) {
  const q = field.value.trim()
  if (q.length < Number(field.dataset.claraAccountMin || 2)) {
    list.replaceChildren()
    return
  }
  const url = new URL(field.dataset.claraAccountSearch, window.location.origin)
  url.searchParams.set("q", q)
  try {
    const rows = await fetchJson(url.pathname + url.search)
    // A later keystroke has asked again: its answer is the one to show.
    if (field.value.trim() !== q || !Array.isArray(rows)) return
    // The username names the account; the address, when there is one, helps tell two
    // people with the same name apart (§2.15).
    list.replaceChildren(...rows.map((row) => el("option", { value: row.username || row.email },
      row.email ? row.display_name + " · " + row.email : row.display_name)))
  } catch (error) {
    // No suggestions: the full address typed by hand still adds the member.
  }
}

function derivedPattern(name) {
  const base = name.trim().toUpperCase().replace(/ /g, "_")
  return base === "" ? "" : base + "_[0-9][0-9][0-9]"
}

ready(() => {
  document.addEventListener("submit", askFirst, true)

  for (const dialog of document.querySelectorAll(".modal[data-clara-autoshow]")) {
    window.bootstrap.Modal.getOrCreateInstance(dialog).show()
  }

  for (const button of document.querySelectorAll("[data-clara-copy]")) {
    const label = button.textContent
    button.addEventListener("click", async () => {
      try {
        if (await copyFrom(button.dataset.claraCopy)) {
          button.textContent = t("tfa.copied")
          setTimeout(() => { button.textContent = label }, 1500)
        }
      } catch (error) {
        // A refused clipboard needs no message: the value is on the page, selected.
      }
    })
  }

  for (const field of document.querySelectorAll("[data-clara-typed-confirm]")) {
    const buttons = field.form ? [...field.form.querySelectorAll("button[type=submit]")] : []
    const sync = () => buttons.forEach((button) => { button.disabled = field.value !== field.dataset.claraTypedConfirm })
    field.addEventListener("input", sync)
    sync()
  }

  for (const field of document.querySelectorAll("[data-clara-account-search]")) {
    const list = document.getElementById(field.getAttribute("list"))
    if (!list) continue
    let timer = null
    field.addEventListener("input", () => {
      clearTimeout(timer)
      timer = setTimeout(() => suggestAccounts(field, list), 250)
    })
  }

  const projectName = document.getElementById("project-project_name")
  const namePattern = document.getElementById("project-participant_names")
  if (projectName && namePattern) {
    let derived = ""
    // The pattern follows the name only while it is empty or still holds the last derivation;
    // anything typed into it by hand — and an edit's stored value — is left alone.
    projectName.addEventListener("input", () => {
      if (namePattern.value !== "" && namePattern.value !== derived) return
      derived = derivedPattern(projectName.value)
      namePattern.value = derived
    })
  }
})
