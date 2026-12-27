package diskops

import "rockshinops/internal/metrics"

// Config holds read-only scan target and cleanup threshold parameters for Storage operations.
type Config struct {
	ScanTargets             []metrics.ScanTarget
	CleanupIdleDays         int
	CleanupDownloadMinBytes int64
}

// Service owns space analysis, quick cleanup, verified trash emptying, and
// macOS app uninstallation behind a single write-serialized deep module.
type Service struct {
	cfg   Config
	files fileOperations
}

func NewService(cfg Config) *Service {
	return &Service{cfg: cfg}
}
