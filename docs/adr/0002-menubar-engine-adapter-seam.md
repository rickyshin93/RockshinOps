---
status: accepted
---

# Separate Menu Bar Engine in Go from Thin Native macOS Adapters

`internal/menubar/native_darwin.m` grew to 3,242 lines interleaving macOS 15/26 WindowServer logic, macOS 27 MenuBarAgent logic, rollback state machines, and AppKit panel UI, requiring 7 clang `#define`/`#import` macro harnesses to test. We move layout planning, section classification, move validation, rollback transitions, and macOS 27 layout persistence into a deep Go engine inside `internal/menubar/`, sitting above a typed OS adapter seam implemented separately for WindowServer 15/26, MenuBarAgent 27, and an in-memory test double, while keeping AppKit panel/overlay rendering and main-thread hover timers in thin Objective-C adapters.

## Considered Options

- **Keep the engine in Objective-C behind `@protocol` adapters**: Rejected because Go provides `go test -race`, compile-time type safety across the Go/native seam, and millisecond unit feedback without compiling Objective-C harnesses on every logic edit.
- **Push AppKit UI timers and events into Go via CGo callbacks**: Rejected because AppKit requires main-thread synchronization and chatty CGo re-entrancy risks main-queue deadlocks.

## Consequences

- Domain regressions are tested directly at the Go engine interface under `-race`.
- Native Objective-C tests shrink to lean adapter contract smoke tests rather than macro-patched full-file recompiles.
