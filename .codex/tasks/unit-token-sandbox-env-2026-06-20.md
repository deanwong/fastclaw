# unit-token-sandbox-env

- Date: 2026-06-20
- Owner: wwj

## Goal

Add configurable getUnitToken support before Docker/E2B sandbox provisioning:

- system-level enable switch
- configurable endpoint base URL
- configurable permission-set-id
- configurable scenario key
- configurable sandbox env key, default `AGENTOS_UNIT_TOKEN`
- use chatter enterprise workcode as `X-External-User-Id`
- inject returned `data.token` into sandbox env

## Status

- [x] Inspect existing sandbox and workcode context flow
- [x] Add config and unit token client
- [x] Add sandbox provision env hook
- [x] Wire agent bindSession before sandbox creation
- [x] Add focused tests / validation
