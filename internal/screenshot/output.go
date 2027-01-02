package screenshot

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type outputs struct {
	sync.Mutex
	dir, format string
	pending     map[uint64]string
	creating    sync.WaitGroup
}

func (o *outputs) setTarget(p ScreenshotSettings, home string) {
	o.Lock()
	defer o.Unlock()
	o.dir, o.format = p.directory(home), p.Format
}

func (o *outputs) allow(id uint64) {
	o.Lock()
	defer o.Unlock()
	if o.pending == nil {
		o.pending = make(map[uint64]string)
	}
	o.pending[id] = ""
}

func (o *outputs) cancel(id uint64) {
	o.Lock()
	tmp := o.pending[id]
	delete(o.pending, id)
	o.Unlock()
	if tmp != "" {
		// Unlink and exclusive rename compete for the same directory entry.
		// If rename already won, the published file belongs to the user.
		if err := os.Remove(tmp); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("cancel screenshot save: %v", err)
		}
	}
}

// Snapshot the format before encoding. A later settings edit must never
// publish JPEG bytes under a PNG extension or redirect an in-flight save.
func (o *outputs) target(id uint64) (dir, format string, ok bool) {
	o.Lock()
	defer o.Unlock()
	_, ok = o.pending[id]
	return o.dir, o.format, ok
}

var errCanceled = errors.New("screenshot canceled")

func (o *outputs) owns(id uint64, tmp string) bool {
	o.Lock()
	defer o.Unlock()
	path, ok := o.pending[id]
	return ok && path == tmp
}

func (o *outputs) create(id uint64, dir string, createTemp func(string, string) (*os.File, error)) (*os.File, error) {
	o.Lock()
	if path, ok := o.pending[id]; !ok || path != "" {
		o.Unlock()
		return nil, errCanceled
	}
	// Join the registration barrier before cancellation can retire this owner.
	o.creating.Add(1)
	o.Unlock()
	defer o.creating.Done()
	f, err := createTemp(dir, ".rockshin-shot-*")
	if err != nil {
		return nil, err
	}
	// Never write image bytes until the owner has accepted the temporary path.
	o.Lock()
	if path, ok := o.pending[id]; !ok || path != "" {
		o.Unlock()
		if cleanup := errors.Join(f.Close(), os.Remove(f.Name())); cleanup != nil {
			return nil, cleanup
		}
		return nil, errCanceled
	}
	o.pending[id] = f.Name()
	o.Unlock()
	return f, nil
}

func (o *outputs) save(id uint64, dir, format string, data []byte, at time.Time) error {
	f, err := o.create(id, dir, os.CreateTemp)
	if err != nil {
		return err
	}
	return o.writeAndPublish(id, f, format, data, at)
}

func (o *outputs) writeAndPublish(id uint64, f *os.File, format string, data []byte, at time.Time) error {
	_, err := f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil {
		err = o.publishUnique(id, f.Name(), format, at, publish)
	}
	return o.finish(id, f.Name(), err)
}

func (o *outputs) finish(id uint64, tmp string, err error) error {
	if err != nil && o.owns(id, tmp) {
		if cleanup := os.Remove(tmp); cleanup != nil && !errors.Is(cleanup, os.ErrNotExist) {
			err = errors.Join(err, cleanup)
		}
	}
	o.Lock()
	defer o.Unlock()
	if o.pending[id] == tmp {
		o.pending[id] = ""
	} else if errors.Is(err, os.ErrNotExist) {
		return errCanceled
	}
	return err
}

func (o *outputs) publishUnique(id uint64, tmp, format string, at time.Time, rename func(string, string) error) error {
	dir := filepath.Dir(tmp)
	base := "RockshinOps-" + at.Format("20060102-150405")
	for n := 1; ; n++ {
		name := base
		if n > 1 {
			name += fmt.Sprintf("-%d", n)
		}
		if !o.owns(id, tmp) {
			return errCanceled
		}
		err := rename(tmp, filepath.Join(dir, name+"."+format))
		if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
}
