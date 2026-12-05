<?php
// A tool that cannot run with the arguments it was given, for a reason the tool itself decided
// rather than the API (AI_Assistant_Design.md §3): a project_name no project carries, or a
// project_id and project_name that name two different projects. `Tools::call()` turns it into an
// `isError` result with this code, the same shape an API refusal takes, so the model reads both
// the same way — and it is kept apart from ApiException because the API never said it.

declare(strict_types=1);

namespace Clara\Mcp;

final class ToolFailure extends \RuntimeException
{
    public function __construct(
        private readonly string $failureCode,
        string $message
    ) {
        parent::__construct($message);
    }

    public function failureCode(): string
    {
        return $this->failureCode;
    }
}
