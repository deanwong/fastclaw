# Development Guide

Use these instructions whenever you are developing this repository.

## Rules

1. Read this guide first before changing code, config, or docs in this repo.
2. When you add a new environment variable, add a matching example entry to `env.example` in the same change.
3. Keep repo changes minimal and consistent with existing patterns.
4. If a change affects runtime behavior, verify the impacted path with the smallest useful test or check.
5. When adding new logs, use `logx` instead of `slog`.

## Principles

- Design and implement tasks with multi-pod deployment in mind.
- Do not assume standalone, single-process, or single-node execution for services or background jobs.
- For dependencies the service already relies on, use deployment-safe capabilities and patterns. For example, Redis-related designs and implementations must support Redis Cluster where applicable.
- Be careful with standalone-only approaches for scheduling, locking, state, caching, or coordination unless the task explicitly proves that single-instance execution is guaranteed.
- Any design or refactoring must consider extensibility, prefer configuration over hard-coding, follow the open-closed principle, and be communicated to the user before implementation.
- Do not hard-code custom development behavior. Prefer environment variables, adding providers, or using the hook system so customization remains configurable, replaceable, and isolated.
- When adding new configuration, reference the scope hierarchy and override mechanism: agent scope > user scope > system scope.
- Treat the system as production-grade: always consider data scale. Lists must be paginated, batch processing must be chunked, and avoid loading large data sets into memory at once.
- For service-to-service HTTP/RPC calls, use `logx.Info` to cover request parameters/body and response body. Large request or response bodies may be truncated, but key routing, identity, business, status, and error fields must remain visible.
- Keep the codebase and documentation brand-neutral; avoid product-specific names such as "FastClaw" in code, comments, configuration, or user-facing strings unless required by an external constraint.
- Consider internationalization (i18n) for the presentation layer during both design and coding; user-facing text, layouts, and formatting should be i18n-ready from the start.

## When adding env vars

- Add the variable to `env.example` with a short comment if its purpose is not obvious.
- Prefer grouping the example near related settings instead of creating a new section.
- Keep example values safe and non-secret.

## Notes

- Do not treat this guide as optional when working in this repo.
- If a requested change would leave `env.example` stale, update the example before finishing.
