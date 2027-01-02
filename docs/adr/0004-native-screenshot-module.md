---
status: accepted
---

# Add native macOS screenshots, screen pins and local OCR to RockshinOps

## Decision and scope

Build an opt-in, offline screenshot workflow in the existing signed menu-bar app on macOS 15+. A separate app would duplicate signing, Screen Recording setup, background residency and updates.

A **Capture Session** freezes all active displays for one selection. The user can snap to a window, drag or resize a region with a pixel loupe, annotate, copy a PNG, save a PNG or JPEG, pin the result or recognize text locally. A **Screen Pin** is an independent, movable floating copy of the rendered selection with Copy, Save and Close actions. It outlives its capture session.

The original v0.6.0 scope excluded scrolling capture and translation. The toolbar extension adds bidirectional scrolling capture, GIF and MP4 recording, QR detection and Apple Translation. Background OCR and indexing, remote recognition or translation services, layer editing and Windows or Linux capture remain out of scope.

## Ownership and integration

- **Host.** Following [ADR-0001](0001-domain-ipc-modules.md), bind `mygo.BindAs("Screenshot", …)` in [main.go](../../main.go). Expose settings reads and writes, capability and shortcut status, permission checks and explicit permission actions. The [tray host](../../desktop_tray.go) shows Capture only when supported and enabled. Screenshot IPC carries no pixels, recognized text or pointer events.
- **Go.** Following [ADR-0002](0002-menubar-engine-adapter-seam.md), `internal/screenshot/` owns settings, shortcut changes, session state, pin accounting and file publication. Inject narrow interfaces for shortcuts, Launcher dismissal and native operations. Never hold a state lock across a synchronous call to the main thread or block the event loop waiting for a worker.
- **Native.** Darwin adapters (`*_darwin.go`, `*_darwin.m`) keep panels, pointer tracking, drawing, text input and pasteboard writes on the AppKit main thread. Capture asynchronously. Use workers for Vision, rendering immutable snapshots, encoding and writing files. Link ScreenCaptureKit and Vision on macOS only. Windows and Linux use a `//go:build !darwin` stub with `supported: false`, explicit unsupported actions, no capture controls or hotkeys, and `CGO_ENABLED=0` builds.
- **Settings.** Keep React lazy per [ADR-0003](0003-frontend-rendering-and-store-seam.md). Use generated MyGo bindings, a framework-free store and keyboard-accessible themed controls. Use the shared [English and Chinese catalogs](../../internal/localization/) for Settings, tray and panels. Keep status codes language independent.

## Configuration and permission

Add `screenshot` to the embedded [rockshinops.json](../../rockshinops.json). Validate defaults at load and user edits before applying them. Persist only the user's enabled state, screenshot and recording shortcuts, save directory and format in `screenshot.json` beside `launcher.json` and `menu-bar.json`.

| Key under `screenshot` | Default |
| --- | --- |
| `enabled`, `defaultShortcut.darwin` | `false`, `Alt+A` |
| `defaultSaveDir`, `defaultFormat` | `~/Desktop`, `png` |
| `captureTimeoutSeconds`, `trayCaptureDelayMs` | `5`, `150` |
| `maxPins`, `maxPinMemoryBytes` | `8`, `67108864` (64 MiB) |
| `maxScrollPixels`, `scrollIntervalMs` | `32000000`, `250` |
| `recording.shortcut`, `recording.countdown`, `recording.maxSeconds` | `Alt+Shift+R`, `3`, `3600` |
| `recording.videoFPS`, `recording.gifFPS`, `recording.gifMaxEdge` | `30`, `10`, `960` |
| `ocrLanguages` | `zh-Hans`, `zh-Hant`, `en-US` |

**Shortcuts.** Register after MenuBar and Launcher at startup. Register nothing while disabled. If either shortcut is taken at startup, report the conflict in Settings and keep the other shortcut and tray capture available. Preserve older screenshot bindings that already use the recording default.

Serialize settings changes and compare the requested shortcut with the binding actually held. When enabling or rebinding, reuse an equivalent active shortcut or register the candidate through `mygo.GlobalShortcut` before releasing the old one. Only the committed binding can trigger capture. A collision leaves the previous state intact. If persistence fails, release only the new registration. After a successful save, switch ownership and release any superseded binding. Disabling also cancels capture and closes pins.

**Screen Recording.** Status reads and capture preflight use `CGPreflightScreenCaptureAccess()` without prompting. Block capture on missing access. Only an explicit permission action may call `CGRequestScreenCaptureAccess()` or open `Privacy_ScreenCapture`. Explain [first-grant relaunch](../menu-bar-management.md#usage-and-boundaries) and recheck on return. Treat runtime `SCStreamErrorUserDeclined` as permission required even after positive preflight. Report other failures separately.

## Session and shutdown

1. **Idle → Capturing.** The shortcut and tray share one entry point. Reject disabled, quitting or busy requests. Reserve a monotonically increasing `sessionGen` before any delay. Dismiss Launcher and exclude its windows and screenshot panels from capture and snap candidates. Hotkeys skip the tray delay. Tray capture waits for menu tracking to end plus the configured delay.
2. **Capturing → Interactive.** Match displays by ID. Request all frames concurrently with [SCScreenshotManager](https://developer.apple.com/documentation/screencapturekit/scscreenshotmanager) using `captureImageWithFilter:configuration:completionHandler:`. One deadline covers discovery and capture. Fail explicitly on an empty or incomplete display set. Present panels together only after every frame succeeds.
3. **Interactive.** Allow one output operation at a time against a fixed selection and edit revision. Keep the selection on recoverable output errors. OCR preview leaves the session open. Successful image or text copy, save or pin ends it.
4. **Return to Idle.** Completion, cancellation, permission denial, display reconfiguration, capture failure or timeout invalidates the generation. Cancel timers, remove observers and overlays and release all session-owned frames, including partial results. Allow immediate retry when enabled and outside quit preparation. Late callbacks release their resources without touching the next session.

Serialize cancellation with each commit. Check the live owner at panel presentation, OCR delivery, pasteboard write, exclusive rename and pin creation. For selection actions the owner is `sessionGen`. For existing pins it is the pin ID. Cancellation before commit suppresses the action. Completed writes stand.

Hiding the main window leaves capture and pins available. Follow [registerQuitLifecycle](../../main.go) for Quit. Pause new work during preparation, preserve resources through deferred attempts and resume on actual cancellation. Final `OnQuit` runs after the event loop stops. Synchronously invalidate owners, remove pending temporary files, close panels, release native resources and unregister owned shortcuts without queuing main-thread work. If a temporary file is being created, finish registering or discarding it before exit. Never wait for rendering, recognition, encoding or file writes.

## Native interaction and pixels

Use one borderless, nonactivating, key-capable `NSPanel` per display with `CanJoinAllSpaces | FullScreenAuxiliary | Stationary`. Test `NSStatusWindowLevel + 1` for menu bar and Dock coverage and IME visibility. Preserve the main window, Dock visibility and current Space. Restore prior focus only if capture took it and the user has not moved elsewhere. Let `NSTextView` handle IME composition and editing keys first. Otherwise handle Esc to cancel, Enter to confirm, ⌘Z and ⌘⇧Z for undo and redo, ⌘C to copy and ⌘S to save.

Track hover across screens. Before selection the loupe shows native pixel coordinates from the top left of the current display and the sampled sRGB color. Shift switches between RGB and HEX. ⌘C samples the current pointer, copies that value and ends capture, even over a suggested window. After selection, keep the existing image and text copy shortcuts.

Use the live window pointer for hover so delayed movement events cannot rewind the loupe. Update immediately on movement and sample between events at the display refresh rate while moving. Pause at rest or on selection. Use the original event positions for mouse-down, dragging and mouse-up. Composite the loupe, dimming bands, outline and labels independently of the frozen image. When resizing an annotated selection, repaint only the changed edges and size badge to preserve clipped edits.

Take a front-to-back `CGWindowListCopyWindowInfo` snapshot of onscreen, non-desktop windows before showing panels. Snap to the first eligible window under the pointer. The crop includes any overlapping content visible in the frozen frame. V1 clips a spanning window or drag to the starting display. This keeps one pixel scale and color profile per selection.

Convert Quartz bounds to AppKit points using the primary display's top edge, then to top-left coordinates local to the chosen display. Request native pixel dimensions from the [filter's content rectangle and scale](https://developer.apple.com/documentation/screencapturekit/sccontentfilter). Use actual frame pixels per display point on each axis. Round lower edges down and upper edges up, clamp to the frame and reject empty crops. Share this mapping across the loupe, annotations and outputs.

Use SDR output, clamp HDR highlights, preserve Display P3 where available and embed the rendered bitmap's matching ICC profile in PNG and JPEG. Keep rectangles, ellipses, straight lines, arrows, brush and highlighter strokes, freehand or rectangular mosaic and blur, text, tags, watermarks and numbered steps as undoable vector edits in frame coordinates. Re-cropping clips edits without destroying them. Each display retains its edits and undo history until the session ends. Composite the visible selection before every output, including OCR.

### Selection and markup

Follow the [Lark desktop screenshot controls](https://www.larksuite.com/hc/en-US/articles/360046532894-take-and-edit-screenshots). Show the pixel dimensions and eight resize handles. Anchor a draggable light toolbar to the right edge of the selection. Keep the active tool’s options adjacent to its button and both rows on the same display. Clicking the active tool again restores selection mode. Clicking the drag grip exposes additional tools without displacing the primary actions.

Keep styles within the capture session. Store the selected style with each edit, including line width, color, text size, tag direction and watermark opacity as applicable. Keep selection chrome and live input controls out of exports. Double-clicking the selection in selection mode or clicking the checkmark copies the image.

### Toolbar extension

Size the editable result card to the text within the available display bounds. Start at the first line and allow vertical scrolling. Detect QR codes locally only in a settled selection, using the same rendered edits as export. Invalidate earlier results on edits or crop changes. Never open a decoded link automatically.

Translate only on request. Run Vision first and send its result to a view-scoped [Apple translation task](https://developer.apple.com/documentation/swiftui/view/translationtask%28source%3Atarget%3Aaction%3A%29). The system may offer to download language packs. The app does not bundle models. The Go and MyGo wrappers compile the Swift bridge for the active macOS target.

Follow the [Feishu recording and scrolling workflow](https://www.feishu.cn/hc/zh-CN/articles/145659580677-录屏和滚动截图). The top selector offers screenshot, recording, scrolling and OCR. The tray has the first three actions. Shift-clicking a tray entry hides the main window. The separate recording shortcut opens selection only. Use a compact pink crosshair loupe for recording. Show the selected region in display points for recording and scrolling. Require an explicit start and reveal recording controls after the countdown. Capture one display region with ScreenCaptureKit, excluding controls and pins. Both formats support pointer, click and camera options. System audio and microphone require MP4. Ask for device permission only on explicit use. Stop at one hour of recorded material. Pause closes the current segment. On finish preview the joined segments, trim, then save through a file picker or copy encoded media to the pasteboard. Cancel, screen changes and quit must stop capture and release session files.

Start scrolling capture before markup. Require explicit initiation before posting any scroll events. Auto-scroll only while a live session has permission and a matching frame. Stop at a stalled page, a failed match, the size limit or user request. Align the live preview to the lower edge of the selection and move it to the opposite side when space is limited. Reuse the screenshot annotation controls when editing the merged image. Only the selected region becomes live. Exclude the overlay and controls from capture, sample one frame at a time and merge vertical overlaps locally. Pause export on ambiguous matches. Keep the original selection for cancellation and enforce the configured pixel limit before growing the image. Use the existing output owner for the user's explicit copy or save.

## Output contracts

**Recording.** Use ScreenCaptureKit to write H.264 segments in a private session directory. Join them with AVFoundation and preview the composition locally. Export only the selected time range. For GIF, scale decoded frames and stream them to ImageIO with a looping playback delay. Copy one encoded media item with the transient pasteboard marker. Download writes to the user-selected location. Release temporary files on teardown. Chat delivery and file attachment rules belong to the destination app.

**Screenshot copy.** Write one item to the general pasteboard containing only `NSPasteboardTypePNG` for images or only `NSPasteboardTypeString` for explicit OCR text copies. Omit the history-restore marker. Avoid `png+txt` because [restoring mixed entries](../../internal/clipboard/clipboard_history_darwin.m) also offers text to image paste targets. After Copy, the [existing recorder](../../internal/clipboard/clipboard_history.go) may store the item and [Clipboard](../../src/clipboard-view.ts) may preview it. History depends on enablement, permission, polling, deduplication and size limits. A second copy can supersede the first before polling.

**Save.** Expand `~/` against the user's home. Create and track a private temporary file in the destination directory. Write, sync and close it before publishing with [Darwin exclusive rename](https://github.com/apple-oss-distributions/xnu/blob/main/bsd/man/man2/rename.2) via `unix.RenamexNp` and `RENAME_EXCL`. Plain [os.Rename](https://pkg.go.dev/os#Rename) can overwrite an existing file.

Use `RockshinOps-YYYYMMDD-HHMMSS.<ext>` with `png` or `jpg`. Only `EEXIST` advances to `-2`, `-3`, etc. Serialize creation, publication and cleanup with cancellation and final quit. On failure or cancellation, unlink the unpublished file even if a worker is still writing. Report missing or unwritable directories, unsupported exclusive rename and cleanup failures without changing destinations or replacing files.

**Pin.** Reserve one slot and the bitmap’s actual storage (`bytesPerRow × height`, checked for overflow) before allocation. Reject either limit violation explicitly. Render into independent storage because a [Core Graphics subimage](https://developer.apple.com/documentation/coregraphics/cgimage/cropping%28to%3A%29) retains its parent. Transfer ownership to a unique pin ID before ending capture. Pins float at `NSFloatingWindowLevel` and fit within visible bounds after display changes. Round the corners only for display. Reveal the close button on hover and keep Copy, Save and Close in the context menu. Copy and Save use the original rendered bitmap across later sessions. Release the slot on failed or canceled creation or on close. Closing invalidates the ID and cancels uncommitted writes. Return the reserved bytes exactly once when no work retains the bitmap, or immediately if allocation fails.

**OCR.** Run [VNRecognizeTextRequest](https://developer.apple.com/documentation/vision/vnrecognizetextrequest) locally at accurate level on an independent rendered crop. Check configured languages against those supported by the active request revision. On the observed Vision reader initialization error, try the previous supported revision once at the same accuracy if it supports every configured language. Skip recovery on cancellation, unsupported languages, empty results and unrelated errors. Follow the [Image to text workflow](https://www.larksuite.com/hc/en-US/articles/953212532471-extract-text-from-an-image). Start recognition on a completed crop when the user chose that mode before selection. Otherwise run it only on explicit request from the toolbar. Allow editing the text and copying the selection or full result. Closing the card returns to markup. Discard stale previews on selection or edit changes. No network calls, bundled model weights or automatic clipboard writes.

## Alternatives and consequences

A WebView canvas adds a rendering dependency to the shortcut path. A Go-owned live drawing model requires per-event cgo calls for strokes, magnification and text composition. Native panels avoid both costs but require dedicated AppKit tests. Use ScreenCaptureKit for visible displays at the [macOS 15 deployment target](../../scripts/mygo.sh). The menu bar's legacy offscreen capture workaround serves a different need.

## Verification required before shipping

- **Headless.** Run `sh scripts/go.sh test -race ./internal/screenshot` with fake adapters. Cover startup conflicts, re-enabling, registration and persistence failures, competing triggers, disable during tray delay, denial, partial timeout and immediate retry with late callbacks. Test both pin limits and simultaneous same-second saves. Race cancellation, pin close and final quit against encoding, temporary writes and publication. Assert no overwritten files, leaked reservations or pending files.
- **Integration.** Run `bun run generate` and update the [MyGo fixture](../../scripts/verify/mygo.mjs), [feature map](../../FEATURE_MAP.md) and [glossary](../../CONTEXT.md). Verify both languages, keyboard access and unsupported states in a dedicated Ego TaskSpace. Run Go and web tests, type checking, frontend build, macOS packaging and Windows/Linux builds. Compare initial bundle sizes.
- **Isolated macOS.** Use synthetic frames and a private pasteboard. Check negative display origins, mixed scales, crop rounding, color profiles, annotation undo and image-only or text-only paste types. Run Vision on known text and a blank image. Check that its input includes the rendered mask. Create pins, simulate display removal and assert they remain on screen. Save an old pin during a new session and verify release of the original frames. Exercise tray text, window close/reopen, canceled quit and final teardown without taking foreground focus.
- **Live media.** Check up/down scrolling and automatic stop with a real document, permission denial, cancellation while writing, input isolation, pause and resume, trim boundaries and pasting in target apps. Check a long recording and display changes with a camera and both audio inputs.
- **Installed devices.** Verify first grant, denial and revocation, real shortcut conflicts, tray capture without the menu, full-screen Space capture without switching, focus handoff, CJK composition, mixed Retina and 1× displays, unplug, P3 output and pasting in target apps. Record hardware, resolution and sample count. Measure p95 from shortcut press to all panels visible separately for cold and warm runs. Proposed warm Apple silicon targets are under 100 ms for one display and 150 ms for two. Report hardware and lifecycle gaps separately from compilation.
