# Device connectivity

The **Devices / 设备连接** sidebar page is separate from **Connections**, which inspects process network sockets. This page is implemented on macOS. Windows and Linux explicitly report it as unsupported.

## Sources and behavior

| Area | Source | Behavior and limits |
| --- | --- | --- |
| Wi-Fi | CoreWLAN shared `CWWiFiClient` | Current interface, connected state, SSID when available, RSSI/noise, negotiated link rate, channel/band/width, PHY and security. Connected state does not depend on a potentially redacted SSID. Link rate is not measured network throughput. |
| Nearby Wi-Fi | `CWInterface.scanForNetworksWithSSID` | Explicit scan only, off the main thread. Requires Location access. One strongest result per SSID/band; unnamed networks are omitted. Results retain their scan time. Joining networks remains in System Settings. |
| Bluetooth | IOBluetooth paired devices | Lists the actual paired-device names and connection states. Connect/disconnect rechecks membership in the paired list. `openConnection` establishes a Bluetooth link; successful completion does not promise a usable audio profile. The UI follows the next system state. Power and pairing stay in System Settings. |
| Bluetooth battery | IORegistry `AppleDeviceManagementHIDEventService` / `BatteryPercent` | Only valid 0–100 values joined by exact normalized `DeviceAddress`. No name matching or private preference files. Many accessories, including some headphones, do not expose a compatible reading. A missing value is not zero. Registry class/property coverage varies by device and macOS release. |
| Audio | CoreAudio output stream configuration and device UID | Lists devices with output channels and selects the default output. Volume uses `kAudioHardwareServiceDeviceProperty_VirtualMainVolume`; fixed-volume outputs remain selectable but have a disabled slider. Selection affects other apps. |

Volume is committed on release or keyboard change. The displayed device UID is retained during a drag, and the native boundary verifies that it is still the default output before writing. Rapid keyboard changes coalesce to the latest user-requested value. Responses from earlier adjustments preserve newer in-progress slider edits and their original output UID. A route change causes an explicit error instead of changing the new route's volume.

The Go device monitor starts on first visit and samples independently every `deviceRefreshSeconds` from root `rockshinops.json` (default 5 seconds). Discovery never scans, connects devices or requests permission. A failed read is explicit. The page keeps scan results separate from live readings, and live updates preserve disclosure and slider interaction state.

## External displays

Open **Devices → External displays** on macOS. Enable DDC/CI in the monitor’s own menu. A display can support brightness, volume, both or neither. If it does not respond, try a direct connection and refresh. Some cables, adapters and docks do not carry DDC/CI.

- Each slider sets a hardware level on its own monitor, even when the keyboard shortcut is off. The monitor’s reported range is mapped to 0–100%. A missing or invalid reply leaves the control unavailable. RockshinOps checks the display UUID and I/O service again before writing and reads the value back.
- **Brightness and volume keys** defaults to off. Allow Accessibility in System Settings to use it. The native listener handles unmodified media keys while the app is running, including with the window closed. Keyboards configured to send standard F-keys may need Fn. Turn off competing media-key handlers before testing.
- Brightness follows the pointer on an active external screen. Volume and mute target the default HDMI or DisplayPort output. With multiple displays, the audio name must uniquely match a display. Headphones, internal speakers, unsupported controls and modified key combinations stay with macOS. Mute sets hardware volume to zero and remembers the preceding level for that monitor in this session. Without a saved level, unmute raises the volume one step.
- The native overlay shows the confirmed percentage. The Devices summary uses DDC/CI for fixed-volume outputs only when the current CoreAudio device UID matches. Keys do not depend on the WebView. When the display layout or default output changes, or the Mac wakes, queued presses expire and enabled shortcuts recheck the hardware.
- Configuration lives in `rockshinops.json`. `defaultDisplayKeys` supplies the initial preference and `displayStepPercent` defaults to 5, rounded to the nearest hardware increment. The app saves the switch in `preferences.json`. The page reuses hardware readings for up to `deviceRefreshSeconds`, and manual refresh bypasses the cache.

The Go service uses MCCS brightness (`0x10`) and speaker volume (`0x62`) over DDC/CI. Apple Silicon uses dynamically resolved IOAVService I²C functions on an external DCP service. Intel uses framebuffer I²C. Some macOS interfaces are private and may change. See the [m1ddc packet implementation](https://github.com/waydabber/m1ddc/blob/main/sources/i2c.m) and [MonitorControl Intel transport](https://github.com/MonitorControl/MonitorControl/blob/main/MonitorControl/Support/IntelDDC.swift) for protocol references.

For hardware acceptance, compare the two sliders and media keys with the monitor’s on-screen menu. Test long presses, mute and restore, move the pointer between screens, and switch to headphones. Repeat with the window closed, then unplug and reconnect the display and test wake from sleep.

## Permissions

Location and Bluetooth authorization are requested only from their page buttons. Denied, restricted or disabled access routes to the relevant System Settings pane. No location coordinates are requested or recorded. The packaged app declares `NSLocationUsageDescription`, `NSLocationWhenInUseUsageDescription` and `NSBluetoothAlwaysUsageDescription`.

Apple documents [Location authorization and required usage descriptions](https://developer.apple.com/documentation/corelocation/requesting-authorization-to-use-location-services) and [SSID access restrictions](https://developer.apple.com/forums/thread/759044). CoreWLAN [scan calls block their calling thread](https://developer.apple.com/documentation/corewlan/cwinterface/scanfornetworks(withssid:)); device scans therefore run in Go's native service, outside AppKit's main thread. Bluetooth controls use the public [IOBluetoothDevice](https://developer.apple.com/documentation/iobluetooth/iobluetoothdevice) API.

Native acceptance must distinguish discovery from real control operations and permission prompts. Current implementation progress and validation limits live in `STATUS.md`.

## Plain-language Wi-Fi overview

The overview has a shared white card. Wi-Fi shows strong/fair/weak signal inline beside its title, with practical guidance in Technical details. It does not claim internet reachability, download speed, latency or connection stability. Disconnected or powered-off Wi-Fi does not reuse a previous signal grade; a missing reading stays unknown. Raw readings, the negotiated link-rate explanation and source are available under the default-open Technical details disclosure. Nearby-network results use the same signal labels. Signal icons light three green bars for strong, two blue for fair, and one amber for weak; missing or disconnected readings light no bars. Text remains alongside the icons. Both disclosures retain the user’s open or closed state during live updates, including permission or redacted-name notices appearing and disappearing.

Root `rockshinops.json` owns `wifiSignalThresholds`: strong at or above −67 dBm, fair from −70 to below −67 dBm, weak below −70 dBm. These are approximate presentation bands based on [Cisco’s RSSI guidance](https://www.cisco.com/c/en/us/support/docs/smb/wireless/CB-Wireless-Mesh/1902-tz-Troubleshooting-Traditional-Cisco-Wireless-Network.html), not an OS-provided quality verdict or a speed test. The thresholds appear in Technical details and are bundled into the frontend.
