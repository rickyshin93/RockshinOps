//go:build !darwin

package metrics

func (w *spaceWalker) visitDir(*spaceNode, string) ([]*spaceNode, bool) {
	return nil, false
}
