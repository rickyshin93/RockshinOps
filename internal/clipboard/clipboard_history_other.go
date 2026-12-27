//go:build !darwin

package clipboard

import "errors"

func clipboardChangeCount() int64            { return 0 }
func peekClipboardChange(int64) (bool, bool) { return false, false }
func readClipboardChange(previous int64, _, _ int) clipboardChange {
	return clipboardChange{count: previous}
}
func writeClipboardContent(clipboardContent) error      { return errors.ErrUnsupported }
func clipboardImagePreview(string, int) ([]byte, error) { return nil, errors.ErrUnsupported }

func observePasteTargets()             {}
func currentPasteTarget() *PasteTarget { return nil }
func activatePasteTarget(int) bool     { return false }
func pasteTargetActive(int) bool       { return false }
func sendPaste(int) bool               { return false }
