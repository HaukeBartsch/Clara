# Vendored front-end libraries

Everything here is served same-origin. No page in this application references a
CDN — the installation must work with no internet access (`ASM-TECH-2`,
`REQ-TECH-001`), and CI greps the shipped templates and assets for fetch
references to external hosts.

There is **no build step** here either (`REQ-TECH-001`): these are upstream
distribution files, copied or derived by the commands below and committed as
they land. Nothing generates them at deploy time.

## Bootstrap 5.3.8

| | |
|---|---|
| Source | `assets/bootstrap-5.3.8-dist.zip` (upstream `bootstrap-5.3.8-dist`) |
| Files taken | `css/bootstrap.min.css`, `js/bootstrap.bundle.min.js` |
| Version pin | 5.3.8 (`Design/Technology_Stack_Design.md` §2 fixes the 5.3.x line) |

```sh
unzip -j assets/bootstrap-5.3.8-dist.zip \
  'bootstrap-5.3.8-dist/css/bootstrap.min.css' \
  'bootstrap-5.3.8-dist/js/bootstrap.bundle.min.js' \
  -d web/assets/vendor/bootstrap/
```

The bundle JS includes Popper, so Popper is not vendored separately. RTL and
non-minified variants are deliberately not taken — one stylesheet per page
(`REQ-UI-040`) and one minified script. The archive carries macOS AppleDouble
entries (`__MACOSX/`, `._*`); they are excluded, and `.gitignore` ignores them.

## Themes — Bootswatch 5.3.8 `darkly`, `yeti`, `slate`, `united`, `materia`

| | |
|---|---|
| Source | `assets/<name>_theme_bootstrap.min.css` — upstream `bootswatch@5.3.8` `dist/<name>/bootstrap.min.css` (MIT) |
| Files written | `themes/<name>/bootstrap.min.css` (full replacements, never layered) |
| SHA-256 (sources in `assets/`) | darkly `a8ad973473c2d1dd38be99901c46f4e7474311eaf3d6d3ed104662c331fd3c50`, yeti `a4c1356b1d98cfec0ad838dfbd919482ceb1e6ff4e3ae317e0c77d5f3071b7f1`, slate `3b948e51bdceaaaa394ecdb4e0eb878dd8c8b81891aefcb1562b51f657a32349`, united `ca105a77d0540ebc096959180b383a2c78da6c2a0bd0c18b44930d7731e21627`, materia `9aef7cbf97dc72c24d2144cf953afbbb102d328c98a68a0a62b8de89e1d94498` |

The `slate`, `united` and `materia` sources were fetched once from jsDelivr (the
`darkly` copy already in `assets/` is byte-identical to the same release there):

```sh
for t in slate united materia; do
  curl -sf "https://cdn.jsdelivr.net/npm/bootswatch@5.3.8/dist/${t}/bootstrap.min.css" \
    -o "assets/${t}_theme_bootstrap.min.css"
done
```

Derive the vendored copies:

```sh
for t in darkly yeti slate united materia; do
  mkdir -p "web/assets/vendor/bootstrap/themes/${t}"
  sed -E 's~@import url\(["'"'"']?https?://[^)]*\)\s*;?~~g' \
    "assets/${t}_theme_bootstrap.min.css" \
    > "web/assets/vendor/bootstrap/themes/${t}/bootstrap.min.css"
done
```

Each theme is a full replacement for `bootstrap.min.css` (`REQ-TECH-027`), so a
page links exactly one stylesheet — the standard file or one theme file, chosen
server-side (`REQ-UI-040`). Darkly and Slate are dark themes: `Config::THEME_COLOR_SCHEMES`
(`web/app/Config.php`) declares `data-bs-theme="dark"` on `<html>` for them, because
Bootswatch keeps a dark theme's component palette behind that selector.

**The Google Fonts `@import` a Bootswatch theme starts with is stripped at
derivation**, which the same requirement mandates: a theme must render completely
offline. The font the themes wanted (Lato for Darkly, Open Sans for Yeti, Ubuntu for
United, Roboto for Materia; Slate imports none) is not
substituted per theme — `web/assets/app.css` sets Geist as the body font for every
theme (`AGENTS.md` "the web interface font is Geist"), so markup and typography
stay identical across themes.

After re-deriving, check that no *fetch* reference survived — license URLs in the
header comment and the `http://www.w3.org/2000/svg` XML namespace inside inline
SVG data URIs are not fetches and must stay:

```sh
grep -o 'url(http[^)]*\|@import url(http[^)]*' web/assets/vendor/bootstrap/themes/*/bootstrap.min.css
```

## Geist

| | |
|---|---|
| Source | `assets/Geist.zip` |
| Files taken | `Geist-VariableFont_wght.ttf`, `Geist-Italic-VariableFont_wght.ttf`, `OFL.txt` |

```sh
unzip -j assets/Geist.zip \
  'Geist/Geist-VariableFont_wght.ttf' \
  'Geist/Geist-Italic-VariableFont_wght.ttf' \
  'Geist/OFL.txt' \
  -d web/assets/vendor/fonts/geist/
```

The variable weight axis (100–900) means two files cover the family; `@font-face`
rules live in `web/assets/app.css`. **`OFL.txt` ships with the font and must not
be removed** — the SIL Open Font License requires the licence to accompany the
font files. Only the TTFs are available here (the upstream Fontsource package
also offers WOFF2); they are served locally either way.

## Geist Mono

| | |
|---|---|
| Source | Google Fonts repository, `ofl/geistmono/` (SIL OFL 1.1, Copyright 2024 The Geist Project Authors) |
| Files taken | `GeistMono[wght].ttf` (saved as `GeistMono-VariableFont_wght.ttf`), `OFL.txt` |
| SHA-256 | `d00e590b8eb3a59acc329b2d044fd143ae935090b7da33199ebee27cc7de8196` (TTF), `1781d2806a07d91c4edf4740b88449fab7d0eadad53f7c351b94cd4d4eb8c00f` (`OFL.txt`) |

```sh
mkdir -p web/assets/vendor/fonts/geist-mono
curl -sfL 'https://github.com/google/fonts/raw/main/ofl/geistmono/GeistMono%5Bwght%5D.ttf' \
  -o web/assets/vendor/fonts/geist-mono/GeistMono-VariableFont_wght.ttf
curl -sfL https://github.com/google/fonts/raw/main/ofl/geistmono/OFL.txt \
  -o web/assets/vendor/fonts/geist-mono/OFL.txt
```

One variable file covers weights 100–900; the `@font-face` rule lives in
`web/assets/app.css`. As with Geist, **`OFL.txt` must stay beside the font**.
The source is the moving `main` branch, so check the SHA-256 above after a fetch.

## Tabulator 6.6.1

| | |
|---|---|
| Source | unpkg `tabulator-tables@6.6.1` (npm, MIT — `LICENSE` taken along) |
| Files taken | `dist/js/tabulator_esm.min.js`, `dist/css/tabulator_bootstrap5.min.css`, `LICENSE` |
| Version pin | 6.6.1 (`Design/Technology_Stack_Design.md` §3 carries the integrity hashes and review date) |

```sh
mkdir -p web/assets/vendor/tabulator
curl -sf https://unpkg.com/tabulator-tables@6.6.1/dist/js/tabulator_esm.min.js \
  -o web/assets/vendor/tabulator/tabulator_esm.min.js
curl -sf https://unpkg.com/tabulator-tables@6.6.1/dist/css/tabulator_bootstrap5.min.css \
  -o web/assets/vendor/tabulator/tabulator_bootstrap5.min.css
curl -sf https://unpkg.com/tabulator-tables@6.6.1/LICENSE \
  -o web/assets/vendor/tabulator/LICENSE
```

The **ESM build** is taken because section modules import it by relative path
(`import { TabulatorFull } from "../vendor/tabulator/tabulator_esm.min.js"`) —
no script tag, no import map, no bundler (`REQ-UI-045`, `REQ-TECH-001`). Only
the `tabulator_bootstrap5` stylesheet is taken: one theme matching the
application's Bootstrap 5.3 markup; it is theme-independent of the Bootswatch
choice (§3.8 in `Design/User_Interface_Design.md`) and a page links it only
when it renders a table. Neither file carries a fetch reference to an external
host (verified against the CI ASM-TECH-2 pattern), so nothing reaches the
network (`ASM-TECH-2`). The tables are the Control Panel's Translations key
list (§5.7, `web/assets/js/translations.js`) and the Record Status Dashboard's
grid (§6.3, `web/assets/js/record-status.js`); their shared defaults live in
`web/assets/app.js` (`REQ-UI-045`, `User_Interface_Design.md` §3.7).

## Swagger UI (`swagger-ui-dist` bundle)

| | |
|---|---|
| Source | `api/docs/swaggerui/` — the bundle the API already embeds for its internal `/docs` page |
| Files taken | `swagger-ui-bundle.js`, `swagger-ui.css` (byte-identical copies) |
| Integrity | JS `sha256:62df541529080464a7660adc793eab7128c6193ce3be24ddc1e0e0a4a63edc2f`, CSS `sha256:1ac324f7dcd27e4b9386b4bd6421271ec147e922a22c05ba24b11515e9aa6321` (`Design/Technology_Stack_Design.md` §3) |

```sh
mkdir -p web/assets/vendor/swagger-ui
cp api/docs/swaggerui/swagger-ui-bundle.js api/docs/swaggerui/swagger-ui.css web/assets/vendor/swagger-ui/
```

Used only by the Control Panel's API documentation section (`web/assets/js/api-docs.js`,
`User_Interface_Design.md` §5.9). The bundle is a **classic script** (webpack UMD attaching
`SwaggerUIBundle` to the global object), so the section module loads it with a script element
instead of importing it. Keep the two copies identical: when the API's bundle is upgraded,
re-run the copy and update both hashes. Neither file carries a fetch reference to an external
host (CI's ASM-TECH-2 check), and the section turns off the one network feature Swagger UI has
by default — the online validator badge.

## d3 + d3-sankey (relevance Sankey)

| | |
|---|---|
| Source | unpkg `d3@7.9.0` and `d3-sankey@0.12.3` (npm, MIT — both `LICENSE` files taken along) |
| Files taken | `dist/d3.min.js` → `d3.v7.min.js`, `dist/d3-sankey.min.js`, `LICENSE` × 2 |
| Version pin | d3 7.9.0, d3-sankey 0.12.3 (`Design/Technology_Stack_Design.md` §3 carries the integrity hashes and review dates) |

```sh
mkdir -p web/assets/vendor/d3
curl -sf https://unpkg.com/d3@7.9.0/dist/d3.min.js \
  -o web/assets/vendor/d3/d3.v7.min.js
curl -sf https://unpkg.com/d3@7.9.0/LICENSE \
  -o web/assets/vendor/d3/LICENSE-d3
curl -sf https://unpkg.com/d3-sankey@0.12.3/dist/d3-sankey.min.js \
  -o web/assets/vendor/d3/d3-sankey.min.js
curl -sf https://unpkg.com/d3-sankey@0.12.3/LICENSE \
  -o web/assets/vendor/d3/LICENSE-d3-sankey
```

Used only by the Control Panel's API documentation section to draw the
relevance Sankey (`REQ-UI-060`, `User_Interface_Design.md` §5.9). Both are
**classic UMD scripts** — d3 attaches `d3` to the global object and d3-sankey
extends that same global with `sankey` — so `web/assets/js/api-docs.js` loads
them with script elements, d3 first (the Swagger bundle's precedent), never as
imports. The data is a generated structure embedded in the page
(`tools/build_relevance_sankey.php` → `web/app/data/relevance_sankey.php`);
neither library fetches anything at runtime and neither file carries an
external reference (CI's ASM-TECH-2 check).

## qrcodejs 1.0.0 (TOTP enrollment QR code)

| | |
|---|---|
| Source | jsDelivr `qrcodejs@1.0.0` (npm, MIT — `LICENSE` taken along) |
| Files taken | `qrcode.min.js`, `LICENSE` |
| Version pin | 1.0.0 — the package's only release (`Design/Technology_Stack_Design.md` §3 carries the integrity hash and review date) |

```sh
mkdir -p web/assets/vendor/qrcodejs
curl -sf https://cdn.jsdelivr.net/npm/qrcodejs@1.0.0/qrcode.min.js \
  -o web/assets/vendor/qrcodejs/qrcode.min.js
curl -sf https://cdn.jsdelivr.net/npm/qrcodejs@1.0.0/LICENSE \
  -o web/assets/vendor/qrcodejs/LICENSE
shasum -a 256 web/assets/vendor/qrcodejs/qrcode.min.js
# c541ef06327885a8415bca8df6071e14189b4855336def4f36db54bde8484f36
```

The jsDelivr copy is byte-identical to `qrcode.min.js` in the npm tarball (whose
registry integrity was checked) and to the file in upstream `davidshimjs/qrcodejs`,
unchanged there since 2013; the npm package itself is a third party's republish, so
check the hash against both when re-vendoring.

Used only by the two TOTP enrollment views — the account page's two-factor section and
the enrollment wizard a mandate opens at sign-in (`User_Interface_Design.md` §2.5) —
through `web/assets/js/two_factor.js`. It is a **classic script** that assigns the global
`QRCode` and is written as sloppy-mode code, so the module loads it with a script element
(the d3/Swagger precedent), never as an import. The page-level panel is hidden until the
code is drawn, so the manual-entry key still works without it. The library makes no
network request, and its only external-looking strings are SVG/XLink namespace URIs, not
fetches (CI's ASM-TECH-2 check passes).
