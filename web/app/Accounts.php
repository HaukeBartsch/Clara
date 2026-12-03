<?php

declare(strict_types=1);

namespace Clara;

// How the pages name an account (Authentication_Authorization_Design.md §2.15): by its
// username, with the address beside it when it has one. Both are unique ignoring letter
// case (REQ-DB-058), so a typed value names at most one account.
final class Accounts
{
    /**
     * The id of the account in $accounts whose username or address equals $identifier,
     * ignoring letter case; 0 when none does. A value with "@" is compared with addresses,
     * any other with usernames — the rule the credential form follows (REQ-AUTH-087).
     *
     * @param list<array<string, mixed>> $accounts
     */
    public static function idNamedBy(array $accounts, string $identifier): int
    {
        $wanted = mb_strtolower(trim($identifier), 'UTF-8');
        if ($wanted === '') {
            return 0;
        }
        $field = str_contains($wanted, '@') ? 'email' : 'username';
        foreach ($accounts as $account) {
            $value = is_string($account[$field] ?? null) ? $account[$field] : '';
            if ($value !== '' && mb_strtolower($value, 'UTF-8') === $wanted) {
                return (int) ($account['id'] ?? 0);
            }
        }

        return 0;
    }

    /**
     * One account-search suggestion for admin.js (§5.3, §5.6): id, username, address (empty
     * without one) and name — nothing else of the user object.
     *
     * @param array<string, mixed> $account
     * @return array{id: int, username: string, email: string, display_name: string}
     */
    public static function suggestion(array $account): array
    {
        return [
            'id' => (int) ($account['id'] ?? 0),
            'username' => (string) ($account['username'] ?? ''),
            'email' => is_string($account['email'] ?? null) ? $account['email'] : '',
            'display_name' => (string) ($account['display_name'] ?? ''),
        ];
    }
}
