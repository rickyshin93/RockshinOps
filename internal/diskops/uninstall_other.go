//go:build !darwin

package diskops

import (
	"context"
	"fmt"
)

func (s *Service) InstalledApps() ([]InstalledApp, error) {
	return nil, fmt.Errorf("app uninstall is available on macOS only")
}
func (s *Service) ReviewApp(ctx context.Context, path string, id uint64) (AppReview, error) {
	return AppReview{}, fmt.Errorf("app uninstall is available on macOS only")
}
func (s *Service) CancelAppReview(id uint64) error {
	return fmt.Errorf("app uninstall is available on macOS only")
}
func (s *Service) ReviewAppQuick(ctx context.Context, path string) (AppReview, error) {
	return AppReview{}, fmt.Errorf("app uninstall is available on macOS only")
}
func (s *Service) RemoveAppFiles(ctx context.Context, id uint64, paths []string) (FileOutcome, error) {
	return FileOutcome{}, fmt.Errorf("app uninstall is available on macOS only")
}
