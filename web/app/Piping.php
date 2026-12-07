<?php
// Values in field texts — piping (User_Interface_Design.md §8.2, REQ-UI-093). A field's label,
// note and section header may name other fields in the branching grammar
// (Data_Validation_Design.md §7.1): `[event][field]`, `[field]` for the form's own event, and a
// checkbox box as `[field(code)]` or `[field___code]`. The page shows the value in place of the
// reference.
//
// Pure functions: which value a reference names is the caller's decision (the shared form
// partial knows the form's own fields, the record controller the stored values outside it), so
// the caller hands in a resolver. This class splits the text, escapes every part, and says how a
// value reads. web/assets/js/form.js mirrors show() for the fields that change while the user
// types.

declare(strict_types=1);

namespace Clara;

final class Piping
{
    /** What an empty value shows (REQ-UI-093): a blank line, the same in every language. */
    public const BLANK = '______';

    /**
     * One reference: an optional event segment and a field segment — a field name, or a box in
     * either spelling. String literals mean nothing in a label, so every bracket counts.
     */
    private const REFERENCE = '/\[([A-Za-z0-9_]+(?:\([A-Za-z0-9_-]+\))?)\](?:\[([A-Za-z0-9_]+(?:\([A-Za-z0-9_-]+\))?)\])?/';

    /**
     * The references of a text, in order: `event` is null for the one-segment shorthand, and
     * `field` the value name it reads — a box in REDCap's spelling becomes `field___code`.
     *
     * @return list<array{raw: string, offset: int, event: ?string, field: string}>
     */
    public static function references(string $text): array
    {
        if (!str_contains($text, '[')) {
            return [];
        }
        preg_match_all(self::REFERENCE, $text, $matches, PREG_SET_ORDER | PREG_OFFSET_CAPTURE);
        $refs = [];
        foreach ($matches as $m) {
            $twoPart = isset($m[2]) && $m[2][0] !== '';
            $refs[] = [
                'raw' => $m[0][0],
                'offset' => $m[0][1],
                'event' => $twoPart ? $m[1][0] : null,
                'field' => DataEntry::boxField($twoPart ? $m[2][0] : $m[1][0]),
            ];
        }

        return $refs;
    }

    /**
     * The text as HTML: plain parts escaped with their line breaks kept (View::lines), and each
     * reference the resolver accepts as a span carrying its value, escaped (REQ-UI-004). The
     * resolver answers null for a bracket that names no field — the text then keeps it as
     * written — or the value's display text, '' for nothing stored.
     *
     * @param callable(?string, string): ?string $resolve (event or null, value name) → display text
     */
    public static function html(string $text, callable $resolve): string
    {
        return self::walk($text, $resolve,
            static fn (string $plain): string => View::lines($plain),
            static fn (array $ref, string $shown): string => '<span class="clara-piped" data-clara-pipe-event="'
                . View::e($ref['event'] ?? '') . '" data-clara-pipe-field="' . View::e($ref['field']) . '">'
                . View::e($shown === '' ? self::BLANK : $shown) . '</span>');
    }

    /**
     * The text with its references replaced, as plain text — for attributes that name a field
     * (§3.9: the required-field warning, a matrix radio's accessible name). Not escaped.
     *
     * @param callable(?string, string): ?string $resolve
     */
    public static function plain(string $text, callable $resolve): string
    {
        return self::walk($text, $resolve,
            static fn (string $plain): string => $plain,
            static fn (array $ref, string $shown): string => $shown === '' ? self::BLANK : $shown);
    }

    /**
     * How a value reads in a text (§8.2): a choice as its label — yes/no in the interface
     * language — a whole checkbox as the labels of its checked boxes, a box as checked or
     * unchecked, anything else as stored (GD-7). '' when there is nothing to show.
     *
     * @param array<string, mixed> $field the field the value name belongs to
     * @param callable(string): string $value value name → stored value ('' for none)
     * @param callable(string): string $t translator
     */
    public static function show(array $field, string $valueName, callable $value, callable $t): string
    {
        $name = (string) ($field['field_name'] ?? '');
        if (($field['field_type'] ?? '') === 'checkbox') {
            $choices = DataEntry::choices((string) ($field['choices'] ?? ''));
            if ($valueName !== $name) {
                return $t((string) $value($valueName) === '1' ? 'record.pipe.checked' : 'record.pipe.unchecked');
            }
            $checked = [];
            foreach ($choices as $choice) {
                if ((string) $value($name . DataEntry::CHOICE_SEPARATOR . $choice['code']) === '1') {
                    $checked[] = $choice['label'];
                }
            }

            return implode(', ', $checked);
        }
        $stored = (string) $value($valueName);
        if ($stored === '') {
            return '';
        }
        foreach (DataEntry::shownChoices($field, $t) as $choice) {
            if ($choice['code'] === $stored) {
                return $choice['label'];
            }
        }

        return $stored;
    }

    /**
     * The field a value name belongs to, among fields keyed by name: the field itself, or the
     * checkbox one of whose boxes it names (REQ-DB-042). Null when it names none.
     *
     * @param array<string, array<string, mixed>> $fields
     * @return array<string, mixed>|null
     */
    public static function fieldOf(array $fields, string $valueName): ?array
    {
        if (isset($fields[$valueName])) {
            return $fields[$valueName];
        }
        $cut = strrpos($valueName, DataEntry::CHOICE_SEPARATOR);
        if ($cut === false) {
            return null;
        }
        $field = $fields[substr($valueName, 0, $cut)] ?? null;

        return $field !== null && in_array($valueName, DataEntry::valueNames($field), true) ? $field : null;
    }

    /**
     * The texts of a field that may carry references: label, note and section header.
     *
     * @param array<string, mixed> $field
     * @return list<string>
     */
    public static function texts(array $field): array
    {
        return array_values(array_filter([
            (string) ($field['field_label'] ?? ''),
            (string) ($field['field_note'] ?? ''),
            (string) ($field['section_header'] ?? ''),
        ], static fn (string $text): bool => str_contains($text, '[')));
    }

    /**
     * @param callable(?string, string): ?string $resolve
     * @param callable(string): string $plain
     * @param callable(array{raw: string, offset: int, event: ?string, field: string}, string): string $piped
     */
    private static function walk(string $text, callable $resolve, callable $plain, callable $piped): string
    {
        $out = '';
        $at = 0;
        foreach (self::references($text) as $ref) {
            $shown = $resolve($ref['event'], $ref['field']);
            if ($shown === null) {
                continue; // names no field: stays in the text as written
            }
            $out .= $plain(substr($text, $at, $ref['offset'] - $at)) . $piped($ref, $shown);
            $at = $ref['offset'] + strlen($ref['raw']);
        }

        return $out . $plain(substr($text, $at));
    }
}
