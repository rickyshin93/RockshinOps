//go:build unix

package screenshot

import (
	"errors"
	"os"
	"testing"
	"time"
)

// macOS unlinks a canceled save even while its encoder holds the file open.
func TestCancelInFlightSave(t *testing.T) {
	testSaveCancellation(t, func(t *testing.T, out *outputs, id uint64, file *os.File, stop func()) {
		resume, done := make(chan struct{}), make(chan error, 1)
		go func() {
			<-resume
			done <- out.writeAndPublish(id, file, "png", []byte("remaining bytes"), time.Now())
		}()
		stop()
		_, statErr := os.Stat(file.Name())
		close(resume)
		if err := <-done; !os.IsNotExist(statErr) || !errors.Is(err, errCanceled) {
			t.Fatal("unfinished save survived cancellation", statErr, err)
		}
	})
}
