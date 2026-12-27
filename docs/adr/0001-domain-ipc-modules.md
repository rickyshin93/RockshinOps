---
status: accepted
---

# Bind Domain Modules Directly via MyGo Multi-Service Bind

RockshinOps previously exposed 102 methods on one root `System` struct inside a flat 118-file `package main`, allowing cross-domain mutex locks and package-level globals to leak freely across unrelated features. We split the Go backend into 9 cohesive domain modules (`System`, `Preferences`, `Battery`, `MenuBar`, `Devices`, `Launcher`, `Clipboard`, `Calculator`, `Storage`) bound directly via `mygo.Bind(...)`, with `package main` reduced to a thin composition root and desktop lifecycle host.

## Considered Options

- **Keep `System` as a forwarding facade over `internal/` packages**: Rejected because a 100-method forwarding shell fails the deletion test (pure indirection) and preserves a monolithic `src/mygo.ts` and browser fixture.
- **Bind each domain module directly via `mygo.Bind(...)`**: Chosen because MyGo natively generates typed domain namespaces from any package and lets the Go compiler enforce module seams and lock isolation.

## Consequences

- `src/mygo.ts`, frontend call sites, and `scripts/verify/mygo.mjs` call domain namespaces instead of a flat `System.*` namespace.
- Cross-domain interactions (such as `Preferences` disabling `Battery` charge management before saving) pass through narrow consumer-defined Go interfaces without nested locks.
