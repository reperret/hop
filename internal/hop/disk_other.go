//go:build !linux

package hop
// Hors Linux (poste de développement), la garde de place disque est désactivée.
func diskFree(string) (int64, bool) { return 0, false }
