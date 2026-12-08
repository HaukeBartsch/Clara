<?php
/**
 * The fields of one instrument form, in position order (§8.2, REQ-UI-025): single fields,
 * matrix groups with the coding stated once, checkbox groups (one value per box, REQ-DB-042),
 * yes/no pairs labelled in the interface language (REQ-DB-043), text areas for notes (REQ-DB-044),
 * section headings, descriptions and headers, calculated values read-only, and a field annotated
 * `@READONLY` shown the way a member without edit rights sees it — its value, no input
 * (REQ-DB-046). Labels, section headers and notes keep their line breaks. Shared by the record view (§8) and the public survey page
 * (§8.8) so the two render one instrument the same way — the evaluator they both run
 * (branching.js, §8.4) reads the same `data-clara-*` attributes from this markup.
 *
 * Reads: $items (DataEntry::layout), $canEdit (inputs vs. read-only text), $exists (history
 * buttons), $identifier (the record-identifier field, shown read-only; '' for none),
 * $recordNaming ('auto' shows it as plain text, REQ-UI-052; default 'manual'), $record,
 * $prefill (stored values by field), $draft (a rejected submission's values, or null),
 * $errors (per-field reasons), $patterns (registry regexes), $formats (default date formats),
 * $piping (REQ-UI-093: the form's event, whether any event names this form — the survey page —
 * and the display text of every reference outside the form, keyed `<event>|<value name>`).
 */

use Clara\DataEntry;
use Clara\Piping;
use Clara\View;

/** Translates a key in the interface language — a yesno field's labels (REQ-DB-043). */
$t = static fn (string $key): string => $view->t($key);

$shown = static fn (string $name): string => $draft !== null && array_key_exists($name, $draft)
    ? (string) $draft[$name] : (string) ($prefill[$name] ?? '');

/**
 * Whether one checkbox box (`<field>___<code>`, REQ-DB-042) shows checked: as a rejected
 * submission left it — a browser posts only checked boxes, so an absent one was unchecked —
 * otherwise as stored.
 */
$isChecked = static fn (string $box): bool => $draft !== null
    ? (string) ($draft[$box] ?? '') !== '' : (string) ($prefill[$box] ?? '') !== '';

/**
 * Piping (§8.2, REQ-UI-093). A reference with no event, or with the form's — any event on the
 * survey page — names a field of this form when the form has it, the evaluator's rule (§8.4): it
 * shows what the form shows, and form.js keeps it in step with the input. Anything else is the
 * controller's: a stored value it read for the page, '' for none. A bracket that names no field
 * stays as written (null), except an event-qualified one on the survey page, which knows only its
 * own fields and shows the blank line for the rest (DEV-UI-30).
 */
$piping = ($piping ?? []) + ['event' => '', 'anyEvent' => true, 'outside' => []];
$ownFields = [];
foreach ($items as $pipeItem) {
    foreach ($pipeItem['fields'] as $pipeField) {
        $ownFields[(string) ($pipeField['field_name'] ?? '')] = $pipeField;
    }
}
$ownValue = static fn (string $valueName): string => str_contains($valueName, DataEntry::CHOICE_SEPARATOR)
    && isset($ownFields[substr($valueName, 0, (int) strrpos($valueName, DataEntry::CHOICE_SEPARATOR))])
    ? ($isChecked($valueName) ? '1' : '')
    : ($valueName === $identifier && $identifier !== '' ? (string) $record : $shown($valueName));
$resolve = static function (?string $event, string $valueName) use ($piping, $ownFields, $ownValue, $t): ?string {
    $own = Piping::fieldOf($ownFields, $valueName);
    if ($own !== null && ($event === null || $piping['anyEvent'] || $event === $piping['event'])) {
        return Piping::show($own, $valueName, $ownValue, $t);
    }
    $key = ($event ?? $piping['event']) . '|' . $valueName;
    if (array_key_exists($key, $piping['outside'])) {
        return (string) $piping['outside'][$key];
    }

    return $piping['anyEvent'] && $event !== null ? '' : null;
};
/** A field text as HTML, its references piped (REQ-UI-093). */
$pipe = static fn (string $text): string => Piping::html($text, $resolve);

/**
 * The display text of a stored value: a choice's label (with its code), anything else the
 * value itself, escaped. Free text is stored as received (DEV-VAL-15), markup included, so it
 * is escaped like every other value (REQ-VAL-031); a notes field keeps its line breaks through
 * `.clara-notes` (white-space: pre-wrap).
 */
$display = static function (array $field, string $value) use ($t): string {
    if ($value === '') {
        return '<span class="text-body-secondary">—</span>';
    }
    foreach (DataEntry::shownChoices($field, $t) as $choice) {
        if ($choice['code'] === $value) {
            return View::e($choice['label']) . ' <span class="text-body-secondary small">(' . View::e($value) . ')</span>';
        }
    }

    return View::e($value);
};

/**
 * The per-field history button (§8.3, REQ-UI-026), drawn as the history icon (app.css): who,
 * when (UTC), old → new. It joins the
 * field's control as the last addon of a Bootstrap input group where the control can hold one
 * (REQ-UI-026), and stands beside the field otherwise; `$class` adds what that position needs.
 */
$historyButton = static fn (string $name, string $class = ''): string =>
    '<button class="btn btn-sm btn-outline-secondary' . ($class !== '' ? ' ' . $class : '') . '" type="button" data-clara-history="'
    . View::e($name) . '" aria-label="' . View::e($view->t('record.history.for', ['field' => $name]))
    . '" title="' . View::e($view->t('record.history.title')) . '"><span class="clara-icon clara-icon-history" aria-hidden="true"></span></button>';

/**
 * The required mark (REQ-VAL-028, §3.9 REQ-UI-092): the visible asterisk is decoration; the word
 * beside it, visually hidden, is part of the label and so of the name of the control or group the
 * label names — a screen reader announces "required" with the field.
 */
$requiredMark = static fn (array $field): string => !empty($field['required'])
    ? '<span class="clara-required" aria-hidden="true"> *</span><span class="visually-hidden"> ('
        . View::e($view->t('record.required')) . ')</span>'
    : '';

/** A label as one line of plain text, for messages that name the field (§3.9) and matrix radios. */
$plainLabel = static fn (array $field): string =>
    trim((string) preg_replace('/\s+/u', ' ', Piping::plain((string) ($field['field_label'] ?? ''), $resolve)))
        ?: (string) ($field['field_name'] ?? '');

/**
 * The attributes record.js reads for the advisory checks and the evaluator (§8.4). A field the
 * page shows without an input — read-only, calculated, the identifier — carries its value for
 * the evaluator in `data-clara-value`; it is already on the page as text.
 */
$fieldAttrs = static function (array $field, ?string $staticValue = null) use ($patterns, $formats, $plainLabel): string {
    $vt = (string) ($field['validation_type'] ?? '');
    $attrs = [
        'data-clara-field' => (string) ($field['field_name'] ?? ''),
        'data-clara-type' => (string) ($field['field_type'] ?? ''),
        'data-clara-branching' => (string) ($field['branching_logic'] ?? ''),
        'data-clara-required' => !empty($field['required']) ? '1' : '',
        // The required-field check names a missing field by its label, never its variable (§3.9).
        'data-clara-label' => !empty($field['required']) ? $plainLabel($field) : '',
        'data-clara-validation' => $vt,
        'data-clara-min' => (string) ($field['validation_min'] ?? ''),
        'data-clara-max' => (string) ($field['validation_max'] ?? ''),
        'data-clara-format' => in_array($vt, ['date', 'datetime'], true)
            ? (string) (($field['validation_format'] ?? '') ?: $formats[$vt]) : '',
        'data-clara-pattern' => (string) ($patterns[$vt] ?? ''),
        'data-clara-choices' => (string) ($field['choices'] ?? ''),
    ];
    $out = $staticValue !== null ? ' data-clara-value="' . View::e($staticValue) . '"' : '';
    foreach ($attrs as $name => $value) {
        if ($value !== '') {
            $out .= ' ' . $name . '="' . View::e($value) . '"';
        }
    }

    return $out;
};
?>
<?php foreach ($items as $item): ?>
    <?php if ($item['section'] !== ''): ?>
        <?php // A section header groups the fields below it (REQ-UI-025): one step under the page title (h4), with a rule. ?>
        <h2 class="h5 fw-semibold border-bottom border-2 pb-1 mt-4 mb-3 clara-section-header"><?= $pipe($item['section']) ?></h2>
    <?php endif; ?>

    <?php if ($item['kind'] === 'matrix'): ?>
        <!-- A matrix group (REQ-DB-014): one row per sub-field, the coding stated once. -->
        <div class="table-responsive mb-3">
            <table class="table table-sm align-middle clara-matrix" data-clara-matrix="<?= View::e($item['group']) ?>">
                <thead><tr>
                    <th scope="col"><span class="visually-hidden"><?= View::e($view->t('record.field')) ?></span></th>
                    <?php foreach ($item['choices'] as $choice): ?>
                        <th scope="col" class="text-center small"><?= View::e($choice['label']) ?>
                            <span class="text-body-secondary">(<?= View::e($choice['code']) ?>)</span></th>
                    <?php endforeach; ?>
                    <th scope="col"><span class="visually-hidden"><?= View::e($view->t('record.history.title')) ?></span></th>
                </tr></thead>
                <tbody>
                <?php foreach ($item['fields'] as $field): ?>
                    <?php
                    $name = (string) $field['field_name'];
                    $value = $shown($name);
                    $rowEditable = $canEdit && !DataEntry::isReadonly($field);
                    $rowError = isset($errors[$name]);
                    $rowNote = ($field['field_note'] ?? '') !== '';
                    // The row's note, then its error, describe each of its radios (§3.9).
                    $rowDescribedBy = implode(' ', array_merge($rowNote ? ['f-' . $name . '-note'] : [], $rowError ? ['f-' . $name . '-error'] : []));
                    // Each radio names its row and choice; a required row says so in that name (§3.9).
                    $rowName = $plainLabel($field) . (!empty($field['required']) ? ' (' . $view->t('record.required') . ')' : '');
                    ?>
                    <tr<?= $fieldAttrs($field, $rowEditable ? null : $value) ?>>
                        <th scope="row" class="fw-normal">
                            <?= $pipe((string) ($field['field_label'] ?? $name)) ?><?= $requiredMark($field) ?>
                            <?php if ($rowNote): ?><div class="form-text mt-0" id="f-<?= View::e($name) ?>-note"><?= $pipe((string) $field['field_note']) ?></div><?php endif; ?>
                            <?php if ($rowError): ?><div class="text-danger small" id="f-<?= View::e($name) ?>-error" data-clara-error><?= View::e($errors[$name]) ?></div><?php endif; ?>
                        </th>
                        <?php foreach ($item['choices'] as $choice): ?>
                            <td class="text-center">
                                <?php if ($rowEditable): ?>
                                    <input class="form-check-input" type="radio" name="value[<?= View::e($name) ?>]" value="<?= View::e($choice['code']) ?>"
                                           aria-label="<?= View::e($rowName . ': ' . $choice['label']) ?>"<?= $rowDescribedBy !== '' ? ' aria-describedby="' . View::e($rowDescribedBy) . '"' : '' ?><?= $rowError ? ' aria-invalid="true"' : '' ?><?= $value === $choice['code'] ? ' checked' : '' ?>>
                                <?php elseif ($value === $choice['code']): ?>
                                    <span aria-label="<?= View::e($choice['label']) ?>">●</span>
                                <?php endif; ?>
                            </td>
                        <?php endforeach; ?>
                        <td class="text-end text-nowrap">
                            <?php if ($rowEditable): ?>
                                <input type="hidden" name="was[<?= View::e($name) ?>]" value="<?= View::e($prefill[$name] ?? '') ?>">
                                <button class="btn btn-sm btn-link p-0 me-1 d-none" type="button" data-clara-reset><?= View::e($view->t('record.reset')) ?></button>
                            <?php endif; ?>
                            <?php if ($exists): ?>
                                <?= $historyButton($name, 'py-0') ?>
                            <?php endif; ?>
                        </td>
                    </tr>
                <?php endforeach; ?>
                </tbody>
            </table>
        </div>
        <?php continue; ?>
    <?php endif; ?>

    <?php
    $field = $item['fields'][0];
    $name = (string) $field['field_name'];
    $type = (string) $field['field_type'];
    $label = (string) ($field['field_label'] ?? '');
    $id = 'f-' . $name;
    $value = $shown($name);
    $isIdentifier = $name === $identifier;
    // `@READONLY` (REQ-DB-046): shown, never an input — on the survey page as well.
    $editable = $canEdit && !DataEntry::isReadonly($field);
    // A rejected box's reason belongs to its checkbox (REQ-DB-042).
    $error = implode('; ', array_values(array_intersect_key($errors,
        array_flip(array_merge([$name], $type === 'checkbox' ? DataEntry::valueNames($field) : [])))));
    $hasNote = ($field['field_note'] ?? '') !== '';
    // What is said about the control travels with it (§3.9, REQ-UI-092): its note, the API's
    // reason for rejecting its value, and the advisory hint — always rendered, so always listed.
    $describedBy = ' aria-describedby="' . View::e(implode(' ', array_merge(
        $hasNote ? [$id . '-note'] : [], $error !== '' ? [$id . '-error'] : [], [$id . '-hint']))) . '"';
    $invalid = $error !== '' ? ' aria-invalid="true"' : '';
    ?>
    <?php if ($type === 'header'): ?>
        <?php // Heading and note share one wrapper, so branching logic shows and hides them together. ?>
        <div class="mt-4 mb-2 clara-field-header-group"<?= $fieldAttrs($field) ?>>
            <h2 class="h5 fw-semibold mb-0 clara-field-header"><?= $pipe($label) ?></h2>
            <?php if ($hasNote): ?><p class="form-text mt-1 mb-0"><?= $pipe((string) $field['field_note']) ?></p><?php endif; ?>
        </div>
        <?php continue; ?>
    <?php endif; ?>
    <?php if ($type === 'description'): ?>
        <p class="clara-field-description"<?= $fieldAttrs($field) ?>><?= $pipe($label) ?>
            <?php if (($field['field_note'] ?? '') !== ''): ?><span class="d-block form-text"><?= $pipe((string) $field['field_note']) ?></span><?php endif; ?></p>
        <?php continue; ?>
    <?php endif; ?>
    <?php if ($type === 'transfer'): ?>
        <?php /* A transfer button (REQ-UI-065) carries no value. It renders only where the
               availability probe said this member may run it right now — absent, never
               disabled (REQ-UI-003) — and never on a survey page, where $transferAccess is
               not set at all. The form it submits lives outside the values form (record.php);
               the button joins it by id, so no transfer control nests in the save form. */ ?>
        <?php // Its note shows below the button, described by it as on any other field (§3.9). ?>
        <?php $transferDescribedBy = $hasNote ? ' aria-describedby="' . View::e($id . '-note') . '"' : ''; ?>
        <?php if (!empty($transferAccess[$name])): ?>
            <div class="mb-3 clara-field clara-transfer">
                <div class="form-label mb-1"><?= $pipe($label !== '' ? $label : $name) ?></div>
                <div class="input-group input-group-sm w-auto">
                    <button class="btn btn-sm btn-primary" type="submit" form="clara-transfer-<?= View::e($name) ?>"<?= $transferDescribedBy ?>><?= View::e($view->t('record.transfer.button')) ?></button>
                    <?php if ($exists): ?>
                        <?php // The button's runs (REQ-UI-091, REQ-API-193), joined to it as its addon. ?>
                        <?= $historyButton($name) ?>
                    <?php endif; ?>
                </div>
                <?php if ($hasNote): ?>
                    <div class="form-text" id="<?= View::e($id) ?>-note"><?= $pipe((string) $field['field_note']) ?></div>
                <?php endif; ?>
            </div>
        <?php elseif (!empty($transferPending[$name])): ?>
            <?php /* A record not saved yet has nothing to probe (REQ-UI-065): the button shows
                   disabled. A disabled button gets no pointer events, so the tooltip sits on a
                   focusable wrapper. No form attribute — there is nothing to submit. */ ?>
            <div class="mb-3 clara-field clara-transfer">
                <div class="form-label mb-1"><?= $pipe($label !== '' ? $label : $name) ?></div>
                <span class="d-inline-block" tabindex="0" title="<?= View::e($view->t('record.transfer.unsaved')) ?>"<?= $transferDescribedBy ?>>
                    <button class="btn btn-sm btn-primary" type="button" disabled aria-disabled="true"><?= View::e($view->t('record.transfer.button')) ?></button>
                </span>
                <?php if ($hasNote): ?>
                    <div class="form-text" id="<?= View::e($id) ?>-note"><?= $pipe((string) $field['field_note']) ?></div>
                <?php endif; ?>
            </div>
        <?php endif; ?>
        <?php continue; ?>
    <?php endif; ?>

    <?php $static = !$editable || $isIdentifier || $type === 'calculated' ? ($isIdentifier ? $record : $value) : null; ?>
    <?php
    // The history button joins a control that can hold an input-group addon — a text, date,
    // dropdown or notes input and a calculated value (REQ-UI-026); radio and checkbox groups and
    // read-only text cannot, and keep it beside the field. The identifier has no history button.
    $hasHistory = $exists && !$isIdentifier;
    $grouped = $hasHistory && ($type === 'calculated' || ($editable && !in_array($type, ['radio', 'yesno', 'checkbox'], true)));
    ?>
    <div class="mb-3 clara-field<?= $error !== '' ? ' clara-field-invalid' : '' ?>"<?= $fieldAttrs($field, $static) ?>>
        <div class="d-flex align-items-start gap-2">
            <div class="flex-grow-1">
                <?php if (in_array($type, ['radio', 'yesno', 'checkbox'], true) && $editable && !$isIdentifier): ?>
                    <div class="form-label mb-1" id="<?= View::e($id) ?>-label"><?= $pipe($label !== '' ? $label : $name) ?><?= $requiredMark($field) ?></div>
                <?php else: ?>
                    <label class="form-label mb-1" for="<?= View::e($id) ?>"><?= $pipe($label !== '' ? $label : $name) ?><?= $requiredMark($field) ?><?php if ($canEdit && !$editable): ?>
                        <span class="badge text-bg-light border ms-1 clara-readonly"><?= View::e($view->t('record.readonly')) ?></span><?php endif; ?></label>
                <?php endif; ?>

                <?php if ($isIdentifier): ?>
                    <?php if (($recordNaming ?? 'manual') === 'auto'): ?>
                        <!-- The record identifier (GD-8) in auto naming mode (REQ-UI-052): the
                             number is the record — text on the page, not a field. -->
                        <div class="form-control-plaintext py-0 clara-value" id="<?= View::e($id) ?>"><?= View::e($record) ?></div>
                    <?php else: ?>
                        <!-- The record identifier (GD-8): the record's name, never edited here. -->
                        <input class="form-control form-control-sm" type="text" id="<?= View::e($id) ?>" value="<?= View::e($record) ?>" readonly>
                    <?php endif; ?>
                <?php elseif ($type === 'calculated'): ?>
                    <!-- Calculated (REQ-VAL-036): a read-only value, recomputed by the API on import. -->
                    <?php if ($grouped): ?><div class="input-group input-group-sm"><?php endif; ?>
                    <output class="form-control form-control-sm bg-body-tertiary" id="<?= View::e($id) ?>"><?= $value === '' ? '<span class="text-body-secondary">—</span>' : View::e($value) ?></output>
                    <?php if ($grouped): ?><?= $historyButton($name) ?></div><?php endif; ?>
                <?php elseif (!$editable && $type === 'checkbox'): ?>
                    <!-- The checked boxes; every box carries its state for the evaluator (§8.4). -->
                    <div class="form-control-plaintext py-0 clara-value" id="<?= View::e($id) ?>">
                        <?php $anyChecked = false; ?>
                        <?php foreach ($item['choices'] as $choice): ?>
                            <?php $box = $name . DataEntry::CHOICE_SEPARATOR . $choice['code']; $on = $isChecked($box); $anyChecked = $anyChecked || $on; ?>
                            <span class="me-2<?= $on ? '' : ' d-none' ?>" data-clara-choice="<?= View::e($box) ?>" data-clara-value="<?= $on ? '1' : '' ?>"
                                  data-clara-choices="<?= View::e('1$' . $choice['label']) ?>">✓ <?= View::e($choice['label']) ?>
                                <span class="text-body-secondary small">(<?= View::e($choice['code']) ?>)</span></span>
                        <?php endforeach; ?>
                        <?php if (!$anyChecked): ?><span class="text-body-secondary">—</span><?php endif; ?>
                    </div>
                <?php elseif (!$editable): ?>
                    <div class="form-control-plaintext py-0 clara-value<?= $type === 'notes' ? ' clara-notes' : '' ?>" id="<?= View::e($id) ?>"><?= $display($field, $value) ?></div>
                <?php elseif ($type === 'dropdown'): ?>
                    <?php if ($grouped): ?><div class="input-group input-group-sm"><?php endif; ?>
                    <select class="form-select form-select-sm<?= $error !== '' ? ' is-invalid' : '' ?>" id="<?= View::e($id) ?>" name="value[<?= View::e($name) ?>]"<?= $describedBy . $invalid ?>>
                        <option value=""></option>
                        <?php foreach ($item['choices'] as $choice): ?>
                            <option value="<?= View::e($choice['code']) ?>"<?= $value === $choice['code'] ? ' selected' : '' ?>><?= View::e($choice['label']) ?></option>
                        <?php endforeach; ?>
                        <?php if ($value !== '' && !in_array($value, array_column($item['choices'], 'code'), true)): ?>
                            <option value="<?= View::e($value) ?>" selected><?= View::e($value) ?></option>
                        <?php endif; ?>
                    </select>
                    <?php if ($grouped): ?><?= $historyButton($name) ?></div><?php endif; ?>
                <?php elseif ($type === 'radio' || $type === 'yesno'): ?>
                    <!-- A yesno field is this pair with the fixed coding 1 = Yes, 0 = No (REQ-DB-043). -->
                    <div role="radiogroup" aria-labelledby="<?= View::e($id) ?>-label"<?= $describedBy . $invalid ?> class="d-flex flex-wrap gap-3">
                        <?php foreach (DataEntry::shownChoices($field, $t) as $i => $choice): ?>
                            <div class="form-check mb-0">
                                <input class="form-check-input" type="radio" id="<?= View::e($id . '-' . $i) ?>" name="value[<?= View::e($name) ?>]"
                                       value="<?= View::e($choice['code']) ?>"<?= $value === $choice['code'] ? ' checked' : '' ?>>
                                <label class="form-check-label" for="<?= View::e($id . '-' . $i) ?>"><?= View::e($choice['label']) ?></label>
                            </div>
                        <?php endforeach; ?>
                        <button class="btn btn-sm btn-link p-0 d-none" type="button" data-clara-reset><?= View::e($view->t('record.reset')) ?></button>
                    </div>
                <?php elseif ($type === 'checkbox'): ?>
                    <!-- One box per choice, each its own value column `<field>___<code>` (REQ-DB-042):
                         a checked box posts 1; an unchecked one posts nothing, and was[…] tells the
                         controller which stored box the user cleared (GD-14). -->
                    <div role="group" aria-labelledby="<?= View::e($id) ?>-label"<?= $describedBy ?> class="d-flex flex-wrap gap-3">
                        <?php foreach ($item['choices'] as $i => $choice): ?>
                            <?php $box = $name . DataEntry::CHOICE_SEPARATOR . $choice['code']; ?>
                            <div class="form-check mb-0">
                                <input class="form-check-input" type="checkbox" id="<?= View::e($id . '-' . $i) ?>" name="value[<?= View::e($box) ?>]" value="1"
                                       data-clara-choice="<?= View::e($box) ?>" data-clara-choices="<?= View::e('1$' . $choice['label']) ?>"<?= $invalid ?><?= $isChecked($box) ? ' checked' : '' ?>>
                                <label class="form-check-label" for="<?= View::e($id . '-' . $i) ?>"><?= View::e($choice['label']) ?></label>
                            </div>
                        <?php endforeach; ?>
                    </div>
                <?php elseif ($type === 'notes'): ?>
                    <?php if ($grouped): ?><div class="input-group input-group-sm"><?php endif; ?>
                    <!-- Multi-line free text (REQ-DB-044). The newline after the tag is the one a
                         parser drops, so a value that starts with a line break keeps it. -->
                    <textarea class="form-control form-control-sm<?= $error !== '' ? ' is-invalid' : '' ?>" id="<?= View::e($id) ?>"
                              name="value[<?= View::e($name) ?>]" rows="5"<?= $describedBy . $invalid ?>>
<?= View::e($value) ?></textarea>
                    <?php if ($grouped): ?><?= $historyButton($name, 'align-self-start') ?></div><?php endif; ?>
                <?php else: ?>
                    <?php
                    $vt = (string) ($field['validation_type'] ?? '');
                    $format = in_array($vt, ['date', 'datetime'], true) ? (string) (($field['validation_format'] ?? '') ?: $formats[$vt]) : '';
                    $mode = ['integer' => 'numeric', 'floating point' => 'decimal'][$vt] ?? 'text';
                    // A date/date-time field the browser control can hold is entered by picking it
                    // rather than typing it (REQ-UI-072): the control carries no offset, so the
                    // stored value shows without its one (§4.1 of Data_Validation_Design.md) and
                    // goes back as stored if left alone — nativeDateValues() in DataEntry.php. A
                    // field with another format, or a stored value in no recognizable shape,
                    // keeps the text input below rather than an empty box over a value it has.
                    $isDate = in_array($vt, ['date', 'datetime'], true);
                    $control = DataEntry::nativeDateControl($field, $format);
                    $entered = $control === '' ? null : DataEntry::nativeDateValue($control, $value);
                    if ($entered === null) {
                        $control = '';
                    }
                    ?>
                    <?php if ($isDate || $grouped): ?>
                        <div class="input-group input-group-sm<?= $isDate ? ' clara-date' : '' ?>">
                    <?php endif; ?>
                    <input class="form-control form-control-sm<?= $error !== '' ? ' is-invalid' : '' ?>" type="<?= $control !== '' ? $control : 'text' ?>" id="<?= View::e($id) ?>"
                           name="value[<?= View::e($name) ?>]" value="<?= View::e($control !== '' ? (string) $entered : $value) ?>"<?= $control === '' ? ' inputmode="' . $mode . '"' : '' ?>
                           <?= $format !== '' && $control === '' ? 'placeholder="' . View::e($format) . '"' : '' ?> autocomplete="off"<?= $describedBy . $invalid ?>>
                    <?php if ($isDate): ?>
                        <?php // The today/now shortcut (REQ-UI-072): form.js fills the current date — and time, here — in this field's own format, and reveals the button with it. ?>
                        <?php // A date-only field cannot take a time, so its shortcut reads "Today"; only a datetime field's is "Now". ?>
                        <?php $nowKey = $vt === 'datetime' ? 'record.now' : 'record.today'; ?>
                        <button class="btn btn-outline-secondary d-none" type="button" data-clara-now><?= View::e($view->t($nowKey)) ?></button>
                    <?php endif; ?>
                    <?php if ($grouped): ?><?= $historyButton($name) ?><?php endif; ?>
                    <?php if ($isDate || $grouped): ?>
                        </div>
                    <?php endif; ?>
                <?php endif; ?>

                <?php if ($editable && !$isIdentifier && DataEntry::isEnterable($field)): ?>
                    <?php foreach (DataEntry::valueNames($field) as $valueName): ?>
                        <input type="hidden" name="was[<?= View::e($valueName) ?>]" value="<?= View::e($prefill[$valueName] ?? '') ?>">
                    <?php endforeach; ?>
                <?php endif; ?>
                <?php if ($hasNote): ?>
                    <div class="form-text" id="<?= View::e($id) ?>-note"><?= $pipe((string) $field['field_note']) ?></div>
                <?php endif; ?>
                <?php if ($error !== ''): ?>
                    <div class="text-danger small" id="<?= View::e($id) ?>-error" data-clara-error><?= View::e($error) ?></div>
                <?php endif; ?>
                <?php // A polite live region, empty while there is nothing to say: never display:none, or the hint that appears is not announced (§3.9). ?>
                <div class="small text-warning-emphasis" id="<?= View::e($id) ?>-hint" data-clara-hint aria-live="polite"></div>
            </div>
            <?php if ($hasHistory && !$grouped): ?>
                <?php // Per-field history beside a control that holds no addon (§8.3, REQ-UI-026). ?>
                <?= $historyButton($name, 'mt-4 py-0') ?>
            <?php endif; ?>
        </div>
    </div>
<?php endforeach; ?>
