<?php
/**
 * The layout for pages with no session and no navigation: login (§2.2), the public
 * password pages (§2.6) and the survey page (§8.8) — a single centred panel, the
 * pattern the reference application uses for its login (DEV-UI-1).
 *
 * It renders with the installation theme, since there is no user context to
 * resolve an override from (§3.8).
 */

use Clara\View;

$pageTitle = $pageTitle ?? ($titleKey !== '' ? $view->t($titleKey) : '');
// A sign-in that a registered application asked for (Sequence K) carries that application's
// name (SSO_CLIENT_n_NAME): its users sign in to it, CLARA only does the work (REQ-UI-095).
$brandName = ($brandName ?? '') !== '' ? $brandName : $view->t('app.name');
?>
<!doctype html>
<html lang="<?= View::e($view->currentLanguage()) ?>" data-bs-theme="<?= View::e($view->colorScheme()) ?>">
<head>
    <meta charset="utf-8">
    <meta name="viewport" content="width=device-width, initial-scale=1">
<?php require __DIR__ . '/../partials/head-meta.php'; ?>
    <link rel="stylesheet" href="<?= View::e($view->stylesheetHref()) ?>">
    <link rel="stylesheet" href="/assets/app.css">
    <?= $view->jsStringBlock() ?>
    <?php foreach ($view->scripts() as $src): ?>
        <script type="module" src="<?= View::e($src) ?>"></script>
    <?php endforeach; ?>
</head>
<body class="clara-standalone">
    <div class="card clara-standalone-card shadow-sm">
        <div class="card-body p-4">
            <div class="clara-brand mb-3"><?= View::e($brandName) ?></div>
            <?php require __DIR__ . '/../partials/alerts.php'; ?>
            <?= $content ?>
        </div>
    </div>
</body>
</html>
