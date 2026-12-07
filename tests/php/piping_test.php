<?php
// Piping — values in field texts (User_Interface_Design.md §8.2, REQ-UI-093): the references a
// text names, the escaped HTML with each piped value in its span, a bracket that names no field
// left as written, and how a value reads — the rules web/assets/js/form.js mirrors.

declare(strict_types=1);

use Clara\Piping;

/** Resolves against a fixed map of `<event or ''>|<value name>` → display text; null otherwise. */
function piping_resolver(array $known): callable
{
    return static fn (?string $event, string $field): ?string => $known[($event ?? '') . '|' . $field] ?? null;
}

$pipingT = static fn (string $key): string => [
    'record.yes' => 'Yes', 'record.no' => 'No',
    'record.pipe.checked' => 'Checked', 'record.pipe.unchecked' => 'Unchecked',
][$key] ?? $key;

describe('piping references (REQ-UI-093)', function (): void {
    it('reads both spellings, a box in REDCap\'s form, and leaves no event on the shorthand', function (): void {
        $refs = Piping::references('Age [age], at [baseline_arm_1][age], box [symptoms(2)] and [follow_up_arm_1][symptoms___3]');

        assert_same([
            [null, 'age'], ['baseline_arm_1', 'age'], [null, 'symptoms___2'], ['follow_up_arm_1', 'symptoms___3'],
        ], array_map(static fn (array $ref): array => [$ref['event'], $ref['field']], $refs));
    });

    it('finds nothing in a text without brackets, and no reference in one that is not a name', function (): void {
        assert_same([], Piping::references('Plain text'));
        assert_same([], Piping::references('Range [0 - 10] or [a.b]'));
    });
});

describe('piping into HTML (REQ-UI-093, REQ-UI-004)', function (): void {
    it('pipes a known field, keeps an unknown bracket as written, and escapes everything', function (): void {
        $html = Piping::html("<b>Weight</b> [kg] of [age]\nat [baseline_arm_1][age]",
            piping_resolver(['|age' => '42 <years>', 'baseline_arm_1|age' => '']));

        assert_same('&lt;b&gt;Weight&lt;/b&gt; [kg] of '
            . '<span class="clara-piped" data-clara-pipe-event="" data-clara-pipe-field="age">42 &lt;years&gt;</span><br>'
            . "\nat "
            . '<span class="clara-piped" data-clara-pipe-event="baseline_arm_1" data-clara-pipe-field="age">______</span>', $html);
    });

    it('gives plain text for attributes, unescaped, with the blank line for nothing stored', function (): void {
        assert_same('Age 42, [kg], ______', Piping::plain('Age [age], [kg], [x]', piping_resolver(['|age' => '42', '|x' => ''])));
    });
});

describe('how a piped value reads (§8.2)', function () use ($pipingT): void {
    $values = static fn (array $stored): callable => static fn (string $name): string => (string) ($stored[$name] ?? '');

    it('shows a choice by its label and yes/no in the interface language', function () use ($pipingT, $values): void {
        $radio = ['field_name' => 'sex', 'field_type' => 'radio', 'choices' => '1$Male##2$Female'];
        assert_same('Female', Piping::show($radio, 'sex', $values(['sex' => '2']), $pipingT));
        assert_same('9', Piping::show($radio, 'sex', $values(['sex' => '9']), $pipingT), 'a code no choice names reads as stored');

        $yesno = ['field_name' => 'ok', 'field_type' => 'yesno', 'choices' => '1$Yes##0$No'];
        assert_same('No', Piping::show($yesno, 'ok', $values(['ok' => '0']), $pipingT));
    });

    it('shows a whole checkbox as its checked labels, a box as checked or unchecked', function () use ($pipingT, $values): void {
        $box = ['field_name' => 'sym', 'field_type' => 'checkbox', 'choices' => '1$Cough##2$Fever##3$Rash'];
        $stored = $values(['sym___1' => '1', 'sym___3' => '1']);

        assert_same('Cough, Rash', Piping::show($box, 'sym', $stored, $pipingT));
        assert_same('Unchecked', Piping::show($box, 'sym___2', $stored, $pipingT));
        assert_same('Checked', Piping::show($box, 'sym___3', $stored, $pipingT));
        assert_same('', Piping::show($box, 'sym', $values([]), $pipingT), 'none checked: nothing to show');
    });

    it('shows any other value exactly as stored, a date with its offset (GD-7)', function () use ($pipingT, $values): void {
        $date = ['field_name' => 'visit', 'field_type' => 'text', 'choices' => ''];
        assert_same('2026-03-01+01:00', Piping::show($date, 'visit', $values(['visit' => '2026-03-01+01:00']), $pipingT));
        assert_same('', Piping::show($date, 'visit', $values([]), $pipingT));
    });

    it('finds the field a value name belongs to, a box included, and none for an unknown name', function (): void {
        $fields = [
            'sym' => ['field_name' => 'sym', 'field_type' => 'checkbox', 'choices' => '1$Cough##2$Fever'],
            'age' => ['field_name' => 'age', 'field_type' => 'text'],
        ];

        assert_same('age', Piping::fieldOf($fields, 'age')['field_name'] ?? null);
        assert_same('sym', Piping::fieldOf($fields, 'sym___2')['field_name'] ?? null);
        assert_same(null, Piping::fieldOf($fields, 'sym___9'), 'not one of its boxes');
        assert_same(null, Piping::fieldOf($fields, 'kg'));
    });
});
