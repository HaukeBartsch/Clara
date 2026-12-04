<?php
/**
 * Project page — Members and tokens (§5.3, is_admin, REQ-UI-013). One row per member (role or
 * "no role — full permissions" per REQ-AUTH-022, whether a token exists, account state), an
 * add form that names the account by its address — assets/js/admin.js suggests enabled
 * accounts that are not members yet as the administrator types (the page's `candidates`
 * region, REQ-API-186) — and per-row role change, token
 * rotation, adoption of an existing REDCap token (REQ-AUTH-090: a masked input, never filled
 * back) and removal. A token value never appears in the table (REQ-API-005): a just-issued
 * one (add, rotate) is shown exactly once above it, read-only, with warning (§3.5) — masked
 * and without its value until Show, which is audited; Copy comes with the shown value
 * (REQ-UI-062).
 *
 * Per-member data-access-group assignment (§5.3 last row) is not on this page yet: no API read
 * returns a member's current groups, and a form that cannot show them would overwrite blindly.
 */

use Clara\View;

/** @var list<array<string, mixed>> $members */
/** @var list<array<string, mixed>> $roles */
/** @var array{token: string, email: string, user_id: int, visible: bool}|null $reveal */
$base = '/projects/' . (int) $projectId . '/members';
$roleOptions = static function (?string $current) use ($roles, $view): string {
    $html = '<option value=""' . ($current === null ? ' selected' : '') . '>' . View::e($view->t('members.no_role')) . '</option>';
    foreach ($roles as $role) {
        $name = (string) ($role['name'] ?? '');
        $html .= '<option value="' . View::e($name) . '"' . ($current === $name ? ' selected' : '') . '>' . View::e($name) . '</option>';
    }

    return $html;
};
?>
<h1 class="h4 mb-3"><?= View::e($view->t('members.title')) ?></h1>

<?php if (!empty($reveal)): ?>
    <div class="alert alert-warning clara-token-reveal" role="status">
        <div class="fw-semibold mb-1"><?= View::e($view->t('members.token_for', ['email' => $reveal['email']])) ?></div>
        <form method="post" action="<?= $base ?>?action=<?= $reveal['visible'] ? 'hide_token' : 'show_token' ?>"
              class="input-group input-group-sm mb-1">
            <?= $view->csrfField() ?>
            <?php if ($reveal['visible']): ?>
                <input class="form-control font-monospace" type="text" readonly id="clara-new-token"
                       value="<?= View::e($reveal['token']) ?>" aria-label="<?= View::e($view->t('members.token')) ?>">
                <button class="btn btn-outline-secondary" type="submit" data-clara-token-hide><?= View::e($view->t('members.hide')) ?></button>
                <button class="btn btn-outline-secondary" type="button" data-clara-copy="#clara-new-token"><?= View::e($view->t('members.copy')) ?></button>
            <?php else: ?>
                <?php // Masked: the value is not in the page at all until Show has been recorded. ?>
                <input class="form-control font-monospace" type="password" readonly id="clara-new-token"
                       value="" placeholder="<?= str_repeat("\u{2022}", 36) ?>"
                       aria-label="<?= View::e($view->t('members.token_masked')) ?>">
                <button class="btn btn-outline-secondary" type="submit" data-clara-token-show><?= View::e($view->t('members.show')) ?></button>
            <?php endif; ?>
        </form>
        <div class="small"><?= View::e($view->t('members.token_once')) ?></div>
    </div>
<?php endif; ?>

<form method="post" action="<?= $base ?>?action=add_member" class="card card-body mb-3">
    <?= $view->csrfField() ?>
    <div class="row g-2 align-items-end">
        <div class="col-md-6">
            <label class="form-label mb-0" for="member-account"><?= View::e($view->t('members.account')) ?></label>
            <input class="form-control form-control-sm" type="text" id="member-account" name="account"
                   required maxlength="200" autocomplete="off" spellcheck="false" list="member-candidates"
                   placeholder="<?= View::e($view->t('members.account_placeholder')) ?>"
                   data-clara-account-search="<?= $base ?>" data-clara-account-min="2">
            <datalist id="member-candidates"></datalist>
        </div>
        <div class="col-md-4">
            <label class="form-label mb-0" for="member-role"><?= View::e($view->t('members.role')) ?></label>
            <select class="form-select form-select-sm" id="member-role" name="role"><?= $roleOptions(null) ?></select>
        </div>
        <div class="col-md-2">
            <button class="btn btn-sm btn-primary w-100" type="submit"><?= View::e($view->t('members.add')) ?></button>
        </div>
    </div>
    <div class="form-text"><?= View::e($view->t('members.add_help')) ?></div>
</form>

<div class="table-responsive">
    <table class="table table-sm align-middle clara-members">
        <thead>
        <tr>
            <th scope="col"><?= View::e($view->t('admin.users.username')) ?></th>
            <th scope="col"><?= View::e($view->t('admin.users.email')) ?></th>
            <th scope="col"><?= View::e($view->t('admin.users.display_name')) ?></th>
            <th scope="col"><?= View::e($view->t('members.role')) ?></th>
            <th scope="col"><?= View::e($view->t('members.token')) ?></th>
            <th scope="col"><span class="visually-hidden"><?= View::e($view->t('admin.users.actions')) ?></span></th>
        </tr>
        </thead>
        <tbody>
        <?php if ($members === []): ?>
            <tr><td colspan="6" class="clara-region-empty"><?= View::e($view->t('members.empty')) ?></td></tr>
        <?php endif; ?>
        <?php foreach ($members as $member): ?>
            <?php
            $uid = (int) ($member['user_id'] ?? 0);
            $address = is_string($member['email'] ?? null) ? $member['email'] : '';
            $username = (string) ($member['username'] ?? '');
            // What a confirmation names the member by (display only, §2.15).
            $email = $username !== '' ? $username : $address;
            $role = isset($member['role']) ? (string) $member['role'] : null;
            ?>
            <tr data-user-id="<?= $uid ?>">
                <td><?= View::e($username) ?>
                    <?php if (empty($member['enabled'])): ?>
                        <span class="badge text-bg-secondary ms-1"><?= View::e($view->t('admin.users.status.disabled')) ?></span>
                    <?php endif; ?>
                </td>
                <td><?= $address !== '' ? View::e($address) : '<span class="text-body-secondary">' . View::e($view->t('admin.users.no_email')) . '</span>' ?></td>
                <td><?= View::e($member['display_name'] ?? '') ?></td>
                <td>
                    <form method="post" action="<?= $base ?>?action=change_role" class="d-flex gap-1">
                        <?= $view->csrfField() ?>
                        <input type="hidden" name="user_id" value="<?= $uid ?>">
                        <input type="hidden" name="email" value="<?= View::e($email) ?>">
                        <label class="visually-hidden" for="role-<?= $uid ?>"><?= View::e($view->t('members.role')) ?></label>
                        <select class="form-select form-select-sm" id="role-<?= $uid ?>" name="role"><?= $roleOptions($role) ?></select>
                        <button class="btn btn-sm btn-outline-secondary" type="submit"><?= View::e($view->t('members.apply')) ?></button>
                    </form>
                </td>
                <td><span class="badge <?= !empty($member['token_present']) ? 'text-bg-success' : 'text-bg-light' ?>"><?= View::e($view->t(!empty($member['token_present']) ? 'members.token_present' : 'members.token_absent')) ?></span></td>
                <td class="text-end text-nowrap">
                    <form method="post" action="<?= $base ?>?action=rotate_token" class="d-inline"
                          data-clara-confirm="<?= View::e($view->t('members.confirm_rotate', ['email' => $email])) ?>">
                        <?= $view->csrfField() ?>
                        <input type="hidden" name="user_id" value="<?= $uid ?>">
                        <input type="hidden" name="email" value="<?= View::e($email) ?>">
                        <button class="btn btn-sm btn-outline-warning" type="submit"><?= View::e($view->t('members.rotate')) ?></button>
                    </form>
                    <?php // Adoption is a migration aid, rarely needed: closed until asked for, so an
                          // empty input never reads as "no token yet" (REQ-AUTH-090). ?>
                    <details class="d-inline-block align-middle clara-adopt">
                        <summary class="btn btn-sm btn-outline-secondary"><?= View::e($view->t('members.adopt_toggle')) ?></summary>
                        <form method="post" action="<?= $base ?>?action=adopt_token" class="d-flex gap-1 mt-1"
                              data-clara-confirm="<?= View::e($view->t('members.confirm_adopt', ['email' => $email])) ?>">
                            <?= $view->csrfField() ?>
                            <input type="hidden" name="user_id" value="<?= $uid ?>">
                            <input type="hidden" name="email" value="<?= View::e($email) ?>">
                            <label class="visually-hidden" for="adopt-<?= $uid ?>"><?= View::e($view->t('members.adopt_label', ['email' => $email])) ?></label>
                            <input class="form-control form-control-sm font-monospace" type="password" id="adopt-<?= $uid ?>" name="token"
                                   required minlength="32" maxlength="32" pattern="[0-9A-F]{32}" autocomplete="off" spellcheck="false"
                                   size="20" placeholder="<?= View::e($view->t('members.adopt_placeholder')) ?>"
                                   title="<?= View::e($view->t('members.adopt_hint')) ?>">
                            <button class="btn btn-sm btn-outline-warning" type="submit"><?= View::e($view->t('members.adopt')) ?></button>
                        </form>
                    </details>
                    <form method="post" action="<?= $base ?>?action=remove_member" class="d-inline"
                          data-clara-confirm="<?= View::e($view->t('members.confirm_remove', ['email' => $email])) ?>">
                        <?= $view->csrfField() ?>
                        <input type="hidden" name="user_id" value="<?= $uid ?>">
                        <input type="hidden" name="email" value="<?= View::e($email) ?>">
                        <button class="btn btn-sm btn-outline-danger" type="submit"><?= View::e($view->t('members.remove')) ?></button>
                    </form>
                </td>
            </tr>
        <?php endforeach; ?>
        </tbody>
    </table>
</div>
