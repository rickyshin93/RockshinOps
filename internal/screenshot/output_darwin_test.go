package screenshot

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestCancelBetweenExclusiveRenameAttempts(t *testing.T) {
	var out outputs
	out.allow(1)
	dir := t.TempDir()
	at := time.Date(2027, 1, 1, 12, 30, 0, 0, time.Local)
	original := filepath.Join(dir, "RockshinOps-20270101-123000.png")
	if err := os.WriteFile(original, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := out.create(1, dir, os.CreateTemp)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	collision, resume, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		err := out.publishUnique(1, f.Name(), "png", at, func(from, to string) error {
			err := publish(from, to)
			if errors.Is(err, os.ErrExist) {
				close(collision)
				<-resume
			} else {
				t.Error("unexpected publication attempt", to, err)
			}
			return err
		})
		done <- out.finish(1, f.Name(), err)
	}()
	select {
	case <-collision:
	case err := <-done:
		t.Fatal("expected a collision", err)
	}
	canceled := make(chan struct{})
	go func() { out.cancel(1); close(canceled) }()
	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Error("cancellation waited for another rename")
	}
	close(resume)
	<-canceled
	if err := <-done; !errors.Is(err, errCanceled) {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != filepath.Base(original) {
		t.Fatal(files, err)
	}
}

func TestConcurrentExclusivePublication(t *testing.T) {
	var out outputs
	dir := t.TempDir()
	at := time.Date(2027, 1, 1, 12, 30, 0, 0, time.Local)
	original := filepath.Join(dir, "RockshinOps-20270101-123000.png")
	if err := os.WriteFile(original, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 1; i <= 16; i++ {
		out.allow(uint64(i))
		wg.Go(func() {
			if err := out.save(uint64(i), dir, "png", []byte(fmt.Sprint(i)), at); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 17 {
		t.Fatal(len(files), err)
	}
	seen := map[string]bool{}
	for _, entry := range files {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil || filepath.Ext(entry.Name()) != ".png" || seen[string(data)] {
			t.Fatal(entry.Name(), err)
		}
		seen[string(data)] = true
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != "original" {
		t.Fatal("original overwritten")
	}
	if err := out.save(1, filepath.Join(dir, "absent"), "jpg", []byte("jpg"), at); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestExistingPinSaveDuringNextCapture(t *testing.T) {
	e, _ := setup(t)
	p := e.settings
	p.Enabled = true
	p.SaveDir = e.home
	if err := e.change(p, true); err != nil {
		t.Fatal(err)
	}
	e.Capture(false)
	e.ready(e.session)
	pin := e.reserve(e.session, 8, 4)
	if !e.commitPin(pin) {
		t.Fatal("pin commit")
	}
	e.end(e.session)
	e.Capture(false)
	e.ready(e.session)
	dir, format, ok := e.out.target(pin)
	if !ok {
		t.Fatal("missing pin owner")
	}
	if err := e.out.save(pin, dir, format, []byte("old pin"), time.Date(2027, 1, 1, 12, 30, 0, 0, time.Local)); err != nil {
		t.Fatal(err)
	}
	e.closePin(pin, true)
	data, err := os.ReadFile(filepath.Join(e.home, "RockshinOps-20270101-123000.png"))
	if err != nil || string(data) != "old pin" || e.phase != interactive {
		t.Fatal("cross-session pin save", err)
	}
}
