<?php
/**
 * The login page (§2.2). What it offers depends on the selected source name: the credentials
 * form — an e-mail address or the username in front of one, plus a password — where a local
 * account or a directory can verify it (GD-18, REQ-AUTH-051), the only path on a first
 * installation without an identity provider (REQ-AUTH-087); and one button per OAuth2 provider
 * whose login needs a browser round trip (REQ-AUTH-066).
 *
 * The source picker appears only when more than one distinct name is configured
 * (REQ-UI-042); with one name, or none named anywhere, that name applies implicitly and
 * the picker is skipped (REQ-AUTH-067). Choosing a name is a POST of its own: it changes
 * what this page offers, and no credential is in flight to protect. No name is preselected
 * and nothing renders below the picker until one is chosen; choosing submits at once
 * (assets/js/login.js) — the picker has no button, so the page requires JavaScript
 * (owner decision 2026-10-03, DEV-UI-13).
 *
 * The password travels browser → PHP over TLS only, is never stored or logged, and is
 * never re-rendered into the page (REQ-AUTH-036).
 */

use Clara\View;
?>
<h1 class="h4 mb-1"><?= View::e(($heading ?? '') !== '' ? $heading : $view->t('login.heading')) ?></h1>

<?php if (($error ?? '') !== ''): ?>
    <?php
    // A message with a link ({link} in its text, e.g. an interrupted sign-in): the text is
    // escaped piece by piece around it; a translation without {link} gets it at the end.
    $errorParts = !empty($errorLink) ? explode('{link}', $error, 2) : [$error];
    ?>
    <div class="alert alert-danger py-2 mt-3" role="alert"><?= View::e($errorParts[0]) ?><?php if (!empty($errorLink)): ?><?= count($errorParts) === 1 ? ' ' : '' ?><a class="alert-link" href="<?= View::e($errorLink['href']) ?>"><?= View::e($errorLink['label']) ?></a><?= View::e($errorParts[1] ?? '') ?><?php endif; ?></div>
<?php endif; ?>

<?php if (!empty($sources)): ?>
    <form method="post" action="/login?action=source" data-clara-source-picker>
        <?= $view->csrfField() ?>
        <input type="hidden" name="next" value="<?= View::e($next ?? '/') ?>">

        <fieldset class="mb-2">
            <legend class="form-label h6 mb-1 visually-hidden"><?= View::e($view->t('login.source_help')) ?></legend>
            <?php
            // One tile per name, each a Bootstrap card — hospital picture across the top, name
            // as card text (VISION_AND_REQUIREMENTS.md, "Adjust login screen") — laid out side
            // by side and wrapping on narrow screens. Each tile is still a real radio: the input
            // is stretched invisibly over the tile inside its label, so keyboard and screen
            // reader behave as with a plain radio group. Once a name is chosen the container
            // carries clara-sources-chosen and the other tiles grey out (app.css, "source tiles").
            ?>
            <?php
            // One hospital picture per tile, picked at random on every render: the icon list is
            // shuffled once for the page so tiles differ from each other, and wraps around if
            // more names than icons are configured.
            $icons = array_values(glob(__DIR__ . '/../assets/hospital_icons/*.png') ?: []);
            shuffle($icons);
            ?>
            <div class="clara-sources<?= !empty($chosen) ? ' clara-sources-chosen' : '' ?>">
                <?php foreach ($sources as $index => $source): ?>
                    <?php
                    // Only a name the user actually chose shows as chosen — never a default.
                    $checked = ($selected ?? '') !== '' && $selected === $source['name'];
                    ?>
                    <label class="clara-source" for="source-<?= $index ?>">
                        <input class="clara-source-input" type="radio" name="source" id="source-<?= $index ?>"
                               value="<?= View::e($source['name']) ?>"<?= $checked ? ' checked' : '' ?>>
                        <span class="clara-source-tile card">
                            <?php if ($icons !== []): ?>
                                <img class="clara-source-icon card-img-top" alt="" aria-hidden="true"
                                     src="/assets/hospital_icons/<?= rawurlencode(basename($icons[$index % count($icons)])) ?>">
                            <?php endif; ?>
                            <span class="card-body">
                                <span class="clara-source-name card-text"><?= View::e($source['name']) ?></span>
                            </span>
                        </span>
                    </label>
                <?php endforeach; ?>
            </div>
        </fieldset>
    </form>
<?php endif; ?>

<?php if (!empty($providers)): ?>
    <!-- One form per provider, because each starts its own authorization-code round trip
         (Sequence A). They are never part of the credential race (§2.9). -->
    <div class="d-grid gap-2 <?= empty($offersForm) ? '' : 'mb-3' ?>">
        <?php foreach ($providers as $provider): ?>
            <form method="post" action="/login?action=oauth">
                <?= $view->csrfField() ?>
                <input type="hidden" name="next" value="<?= View::e($next ?? '/') ?>">
                <input type="hidden" name="provider" value="<?= View::e((string) $provider['index']) ?>">
                <button class="btn btn-outline-primary w-100 d-flex align-items-center justify-content-center gap-2" type="submit">
                    <?php // A neutral padlock, drawn in currentColor so it follows the button in light and dark mode. ?>
                    <svg class="flex-shrink-0" width="18" height="18" viewBox="0 0 24 24" fill="none"
                         stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"
                         aria-hidden="true" focusable="false">
                        <rect x="4.5" y="10.5" width="15" height="10.5" rx="2.25"/>
                        <path d="M8 10.5V7.5a4 4 0 0 1 8 0v3"/>
                        <path d="M12 14.75v2.5"/>
                    </svg>
                    <span><?= View::e($view->t('login.provider.submit', ['provider' => (string) $provider['label']])) ?></span>
                </button>
            </form>
        <?php endforeach; ?>
    </div>
<?php endif; ?>

<?php if (!empty($offersForm)): ?>
    <?php
    // Beside provider buttons the credential form serves only users with a local (or
    // directory) account, so it waits behind "Sign in with a local account" — a <details>,
    // which needs no script. It opens by itself when a credential attempt comes back (the
    // username is filled in again), and is shown as before when it is the only way in.
    $collapsible = !empty($providers);
    ?>
    <?php if ($collapsible): ?>
    <details class="clara-local-login"<?= ($email ?? '') !== '' ? ' open' : '' ?>>
        <summary class="text-center small link-primary mb-3"><?= View::e($view->t('login.local.toggle')) ?></summary>
    <?php endif; ?>
    <form method="post" action="/login?action=credentials" autocomplete="on">
        <?= $view->csrfField() ?>
        <input type="hidden" name="next" value="<?= View::e($next ?? '/') ?>">

        <!-- One field takes a username or an address; the API resolves a value with "@"
             by address and anything else by username (REQ-AUTH-087, §2.15). That is why it
             is not type="email": a browser would reject a bare username before submitting.
             The form field keeps its historic name "email"; PHP sends it to the API as
             `identifier`. -->
        <div class="mb-3">
            <label class="form-label" for="login-email"><?= View::e($view->t('login.identifier')) ?></label>
            <input class="form-control" type="text" id="login-email" name="email" required
                   autocomplete="username" autocapitalize="none" spellcheck="false"
                   value="<?= View::e($email ?? '') ?>">
        </div>

        <div class="mb-3">
            <label class="form-label" for="login-password"><?= View::e($view->t('login.password')) ?></label>
            <!-- No value attribute: a rejected attempt re-renders the page, and the
                 password must not come back with it. -->
            <input class="form-control" type="password" id="login-password" name="password" required
                   autocomplete="current-password">
        </div>

        <button class="btn btn-primary w-100" type="submit"><?= View::e($view->t('login.submit')) ?></button>

        <!-- "Forgot password?" sits with the form it applies to (§2.2). It is meaningful
             only for a local account, and that is not something this page can know about an
             address it has not seen — which is exactly why /password-reset answers the same
             way whatever it was asked (REQ-AUTH-062). -->
        <p class="text-center mt-2 mb-0">
            <a class="small" href="/password-reset"><?= View::e($view->t('login.forgot')) ?></a>
        </p>
    </form>
    <?php if ($collapsible): ?>
    </details>
    <?php endif; ?>
<?php elseif (empty($providers) && !empty($chosen)): ?>
    <!-- Nothing configured can verify a password. Saying so beats a form whose answer is
         always "not recognised" (§2.2). -->
    <p class="text-body-secondary mb-0"><?= View::e($view->t('login.no_credentials')) ?></p>
<?php endif; ?>
